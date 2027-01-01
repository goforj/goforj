package deploy

import (
	"context"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/rogpeppe/go-internal/lockedfile"
	"goforj.dev/command"
	"goforj.dev/internal/atomicfile"
	"goforj.dev/internal/build"
	"goforj.dev/internal/compose"
	"goforj.dev/internal/envcontract"
	"gopkg.in/yaml.v3"
)

const deploymentDir = "deploy/production"
const deploymentHeader = compose.GeneratedHeader

// RenderCmd packages Linux binaries for a standalone Compose directory.
type RenderCmd struct {
	Arch    string
	Ingress string
	Publish []string
}

// Define exposes cross-compilation without needing a running Docker daemon.
func (c *RenderCmd) Define(cmd *command.Command) {
	cmd.Name("deploy:render").Summary("Build a portable production Compose directory")
	cmd.Description(`Build for the Linux host's architecture without contacting Docker.
  forj deploy:render --arch amd64

Copy the listed files from deploy/production privately, including .env.
In the copied directory, run forj deploy and confirm the Compose project name.
Scripts can use forj --confirm PROJECT deploy. Direct Compose commands skip GoForj's volume checks.
To close previous TCP and UDP ports, run forj deploy --publish none in the new bundle without mappings.
To update a managed HTTPS deployment, run forj deploy from the Project root.`)
	cmd.Flag(&c.Ingress).Default("loopback").In("loopback", "external").Help("Use loopback ports or leave routing to an external proxy")
	cmd.Flag(&c.Arch).Default(runtime.GOARCH).In("amd64", "arm64").Help("Target Linux architecture")
	deploymentPublishFlag(cmd, &c.Publish)
}

// Run publishes the same artifacts used by deploy.
func (c *RenderCmd) Run(ctx context.Context) error {
	unlock, err := lockDeployment()
	if err != nil {
		return err
	}
	defer unlock()
	plan, err := planDeployment()
	if err != nil {
		return err
	}
	plan.configureIngress(c.Ingress)
	if err := plan.configurePorts(c.Publish); err != nil {
		return err
	}
	plan.reportChanges()
	if err := plan.build(ctx, c.Arch); err != nil {
		return err
	}
	plan.offline = true
	// Include the App set so removing a worker also invalidates its old bundle's start command.
	if err := plan.labelBuilds("portable:" + strings.Join(plan.apps, ",")); err != nil {
		return err
	}
	if err := plan.render(); err != nil {
		return err
	}
	deploymentProgress.Infof("Copy these paths privately from %s to the target host", deploymentDir)
	files := plan.transferFiles()
	for _, path := range files {
		fmt.Fprintln(os.Stderr, "          "+path)
	}
	if plan.override {
		deploymentProgress.Infof("Also copy any files referenced by compose.override.yaml")
	} else if unused := unreferencedBuilds(files); len(unused) > 0 {
		deploymentProgress.Infof("Other local builds outside this portable bundle")
		for _, path := range unused {
			fmt.Fprintln(os.Stderr, "          "+path)
		}
	}
	deploymentProgress.Infof("In the copied directory, run forj deploy and confirm %s", plan.Name)
	deploymentProgress.Infof("For scripts, use forj --confirm %s deploy", plan.Name)
	return nil
}

// lockDeployment serializes portable renders that share the checkout's output directory.
func lockDeployment() (func(), error) {
	if err := requireDeploymentProject(); err != nil {
		return nil, err
	}
	dir := filepath.Join("_data", "forj")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	return lockedfile.MutexAt(filepath.Join(dir, "production.lock")).Lock()
}

// prepareDeploymentDir excludes staged images before a revision-pinned deploy rechecks the checkout.
func prepareDeploymentDir(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	ignorePath := filepath.Join(dir, ".gitignore")
	if _, err := os.Lstat(ignorePath); !os.IsNotExist(err) {
		return err
	}
	return atomicfile.Write(ignorePath, []byte("image-*/\n.build-*/\n.env\n"), 0644)
}

// build stages immutable image contexts without replacing a previous release's Compose files.
func (p deploymentPlan) build(ctx context.Context, arch string) error {
	dir := p.work.directory()
	if err := prepareDeploymentDir(dir); err != nil {
		return err
	}
	buildPath, removeTool, err := deploymentBuildPath(ctx)
	if err != nil {
		return err
	}
	defer removeTool()
	deploymentProgress.Actionf("Packaging %s for linux/%s", p.Name, arch)
	for _, name := range p.apps {
		image, err := packageDeploymentApp(ctx, dir, name, arch, p.source, buildPath)
		if err != nil {
			return err
		}
		p.setImage(name, image, arch)
	}
	if len(p.Listeners) != 0 {
		deploymentProgress.Actionf("Building GoForj Ingress for linux/%s", arch)
		image, err := packagePortProxy(ctx, dir, arch)
		if err != nil {
			return err
		}
		p.setImage(portProxyService, image, arch)
	}
	return nil
}

// render publishes the portable bundle after destination and route checks have succeeded.
func (p deploymentPlan) render() error {
	create, err := needsEnvironment(p.work.directory())
	if err != nil {
		return err
	}
	var missing map[string]string
	if !create {
		missing, err = p.missingDatabasePasswords(p.work.directory())
		if err != nil {
			return err
		}
	}
	if create != p.createEnv || !maps.Equal(missing, p.newPasswordKeys) {
		return fmt.Errorf("%s/.env changed during the build. Check the file and retry", deploymentDir)
	}
	dir := p.work.directory()
	if !create {
		ids, err := readVolumeIDs(dir)
		if err != nil {
			return err
		}
		if !maps.Equal(ids, p.volumeIDs) {
			return fmt.Errorf("%s/.env changed during the build. Check the file and retry", deploymentDir)
		}
	}
	if p.offline && (create || len(missing) != 0) {
		if err := p.prepareOfflineCredentials(dir); err != nil {
			return err
		}
	}
	p.labelVolumes()
	if err := p.publish(dir); err != nil {
		return err
	}
	if p.offline {
		deploymentProgress.Successf("Rendered %s", dir)
	}
	if p.offline && (p.createEnv || len(p.newPasswordKeys) > 0) {
		deploymentProgress.Infof("Back up %s/.env privately with this bundle.", deploymentDir)
	}
	return nil
}

// publish creates private keys once and leaves operator-owned overrides intact.
func (s deploymentStack) publish(dir string) error {
	files := []string{"compose.yaml"}
	if _, err := os.Stat(filepath.Join(dir, "compose.override.yaml")); err == nil {
		files = append(files, "compose.override.yaml")
	} else if !os.IsNotExist(err) {
		return err
	}
	binding := map[string]any{"project": s.Name, "files": files, "apps": s.Apps, "migrations": s.Migrations, "env_file": ".env"}
	if err := atomicfile.Write(filepath.Join(dir, ".env.example"), s.environmentExample(), 0644); err != nil {
		return err
	}
	if _, err := envcontract.Initialize(dir); err != nil {
		return err
	}
	if err := s.ensureCredentials(dir); err != nil {
		return err
	}
	for _, doc := range []struct {
		name string
		body any
	}{{"forj.deploy.yml", binding}, {"compose.yaml", s}} {
		data, err := yaml.Marshal(doc.body)
		if err != nil {
			return err
		}
		if err := atomicfile.Write(filepath.Join(dir, doc.name), append([]byte(deploymentHeader), data...), 0644); err != nil {
			return err
		}
	}
	return nil
}

// deploymentBuildPath supplies Wire to child builds without changing the runner's Go installation.
func deploymentBuildPath(ctx context.Context) (string, func(), error) {
	path := os.Getenv("PATH")
	if _, err := exec.LookPath("wire"); err == nil {
		return path, func() {}, nil
	}
	dir, err := os.MkdirTemp("", "forj-deploy-wire-")
	if err != nil {
		return "", nil, err
	}
	remove := func() { os.RemoveAll(dir) }
	deploymentProgress.Actionf("Preparing Wire for this build")
	if _, err := build.InstallWire(ctx, dir); err != nil {
		remove()
		return "", nil, err
	}
	return dir + string(os.PathListSeparator) + path, remove, nil
}
