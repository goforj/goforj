package forj

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rogpeppe/go-internal/lockedfile"
	"goforj.dev/command"
	"goforj.dev/console"
	"goforj.dev/internal/clioutput"
	"goforj.dev/internal/compose"
	"goforj.dev/internal/envcontract"
	"goforj.dev/internal/provision"
	"goforj.dev/project"
	"gopkg.in/yaml.v3"
)

// DeployRenderCmd packages Linux binaries for a standalone Compose directory.
type DeployRenderCmd struct {
	Arch    string
	Ingress string
	Publish []string
}

// Define exposes cross-compilation without needing a running Docker daemon.
func (c *DeployRenderCmd) Define(cmd *command.Command) {
	cmd.Name("deploy:render").Summary("Build a portable production Compose directory")
	cmd.Description(`Build for the Linux host's architecture without contacting Docker.
  forj deploy:render --arch amd64

Copy deploy/production privately, including .env and all image directories.
In that directory on the host, run forj deploy or docker compose up -d --build --wait.
To update a managed HTTPS deployment, run forj deploy from the Project root.`)
	cmd.Flag(&c.Ingress).Default("loopback").In("loopback", "external").Help("Use loopback ports or leave routing to an external proxy")
	cmd.Flag(&c.Arch).Default(runtime.GOARCH).In("amd64", "arm64").Help("Target Linux architecture")
	deploymentPublishFlag(cmd, &c.Publish)
}

// Run publishes the same artifacts used by deploy.
func (c *DeployRenderCmd) Run(ctx context.Context) error {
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
	if err := plan.publishPorts(c.Publish); err != nil {
		return err
	}
	if err := plan.build(ctx, c.Arch, ""); err != nil {
		return err
	}
	if err := plan.render(); err != nil {
		return err
	}
	deploymentProgress.Infof("Copy the entire directory, including .env, privately to the target host.")
	deploymentProgress.Infof("In the copied directory, run forj deploy or docker compose up -d --build --wait")
	return nil
}

// DeployCmd selects a Docker destination independently of the portable artifacts.
type DeployCmd struct {
	Publish           []string
	DryRun            bool
	NoInteraction     bool
	Host              string
	Revision          string
	Ingress           string
	Domain            string
	Verbose           bool
	JSON              bool
	Provision         bool
	GrantDockerAccess bool
}

// Define keeps deployment from source to one command.
func (c *DeployCmd) Define(cmd *command.Command) {
	cmd.Name("deploy").Summary("Deploy with Compose. Run without flags for guided first deployment.")
	cmd.Description(`Examples
  forj deploy --dry-run
  forj deploy --host deploy@server.example.com --domain shop.example.com
  forj deploy --domain shop.example.com --ingress native
  forj deploy --domain api.example.com --ingress pooled
  forj deploy --publish 9000:7000/tcp --publish 9000:7000/udp
  forj deploy:status
  forj --env production about

Run forj deploy again to reuse this checkout's destination.
Use forj --env production --help to see the deployed Apps and stack commands.
Use forj deploy:render to build a portable directory without Docker.`)
	cmd.Flag(&c.DryRun).Help("Preview Apps, routing and migrations without building, writing files or contacting the host")
	cmd.Flag(&c.NoInteraction).Help("Use the saved destination or active Docker context without prompts")
	cmd.Flag(&c.Host).Help("SSH destination [user@]host[:port] (defaults to saved host or active Docker context)")
	cmd.Flag(&c.Revision).Help("Require a clean checkout at this full Git commit ID")
	cmd.Flag(&c.Ingress).In("loopback", "external", "native", "pooled").Help("Use loopback ports, an external proxy, or a Go preview with --domain (native or pooled HTTP/1.1)")
	cmd.Flag(&c.Domain).Help("Serve the default HTTP App through shared HTTPS on ports 80 and 443")
	deploymentPublishFlag(cmd, &c.Publish)
	cmd.Flag(&c.Provision).Help("Install Docker if needed on an explicitly selected SSH host")
	cmd.Flag(&c.GrantDockerAccess).Help("With --provision, grant the SSH login root-equivalent Docker group access")
	cmd.Flag(&c.JSON).Help("Write a deployment report to stdout and progress to stderr")
	cmd.Flag(&c.Verbose).Help("Stream Docker startup details and show recent logs if a temporary App fails readiness")
}

// Run targets the daemon's architecture even when the developer builds on another machine.
func (c *DeployCmd) Run(ctx context.Context) error {
	if c.DryRun {
		if err := requireDeploymentProject(); err != nil {
			return err
		}
	} else {
		unlock, err := lockDeployment()
		if err != nil {
			return err
		}
		defer unlock()
	}
	if err := verifyDeploymentRevision(ctx, c.Revision); err != nil {
		return err
	}
	target, err := deploymentDestination()
	if err != nil {
		return err
	}
	guided := c.firstRun(target) && deploymentTerminal()
	if err := c.resolveTarget(target); err != nil {
		return err
	}
	history, err := readDeploymentHistory()
	if err != nil {
		return err
	}
	plan, err := planDeployment()
	if err != nil {
		return err
	}
	stack := plan.deploymentStack
	stack.configureIngress(c.Ingress)
	if !guided {
		if err := stack.route(c.Domain); err != nil {
			return err
		}
	}
	if err := stack.publishPorts(c.Publish); err != nil {
		return err
	}
	if c.DryRun {
		return plan.preview(os.Stdout, *c)
	}
	if err := checkDeploymentCompose(ctx); err != nil {
		return err
	}
	if guided {
		if err := c.askDestination(ctx, plan.projectName, plan.defaultHTTP(), os.Stdin, os.Stderr); err != nil {
			return err
		}
		if err := stack.route(c.Domain); err != nil {
			return err
		}
	}
	if c.Provision {
		if err := provision.Deploy(ctx, c.Host, provision.Options{Grant: c.GrantDockerAccess, Verbose: c.Verbose}, os.Stderr); err != nil {
			return err
		}
	}
	engine, err := c.inspectDocker(ctx)
	if err != nil {
		return err
	}
	if target.Project == stack.Name && target.Host == c.Host && history.Active.Project == stack.Name {
		if err := target.checkDaemon(engine.id, history.Active.Daemon); err != nil {
			return err
		}
	}
	// A Compose override can change or remove the generated host bindings.
	if !plan.override {
		if err := checkPortConflicts(ctx, engine.args, stack.Name, slices.Sorted(maps.Keys(stack.Listeners))); err != nil {
			return err
		}
	}
	if err := plan.build(ctx, engine.arch, c.Revision); err != nil {
		return err
	}
	if err := c.apply(ctx, plan, engine, history); err != nil {
		return err
	}
	return c.report(ctx, plan, engine)
}

// apply releases the host lock before optional port and certificate checks.
func (c DeployCmd) apply(ctx context.Context, plan *deploymentPlan, engine deploymentEngine, history deploymentHistory) (runErr error) {
	stack := plan.deploymentStack
	releaseLock, err := lockDeploymentHost(ctx, engine.args, stack.Name)
	if err != nil {
		return err
	}
	defer func() { runErr = errors.Join(runErr, releaseLock()) }()
	if err := verifyDeploymentRevision(ctx, c.Revision); err != nil {
		return err
	}
	if err := plan.checkExistingVolumes(ctx, engine.args); err != nil {
		return err
	}
	if len(c.Publish) == 0 {
		if err := checkSavedPorts(ctx, engine.args, stack.Name); err != nil {
			return err
		}
	}
	if c.Domain != "" {
		deploymentProgress.Actionf("Preparing shared HTTPS for %s on ports 80 and 443", c.Domain)
	}
	if err := stack.prepareProxy(ctx, engine.args, engine.arch); err != nil {
		return err
	}
	if err := plan.render(); err != nil {
		return err
	}
	release, err := stack.release(engine.id)
	if err != nil {
		return err
	}
	if len(stack.Migrations) > 0 {
		deploymentProgress.Infof("Migrations run before App replacement. Keep schema changes compatible with the running release. Automatic rollback is disabled.")
	}
	deploymentProgress.Actionf("Starting %s and waiting for readiness", stack.Name)
	if err := history.deploy(ctx, c.Host, engine.args, stack, release, c.Verbose); err != nil {
		return err
	}
	if slices.Equal(c.Publish, []string{"none"}) {
		if err := removePortProxy(ctx, engine.args, stack.Name); err != nil {
			return fmt.Errorf("check the published ports with forj deploy:status and retry forj deploy --publish none: %w", err)
		}
	}
	if err := stack.bindSource(c.Host); err != nil {
		return err
	}
	release.Revision = c.Revision
	if err := history.record(release); err != nil {
		return fmt.Errorf("deployment running but release history could not be saved: %w", err)
	}
	return nil
}

// report uses the daemon's published ports so operators can reach the new release immediately.
func (c DeployCmd) report(ctx context.Context, plan *deploymentPlan, engine deploymentEngine) error {
	stack := plan.deploymentStack
	deploymentProgress.Successf("Services ready · %s", stack.Name)
	report := deploymentReport{Revision: c.Revision, SchemaVersion: 1, Project: stack.Name, Environment: "production", Host: c.Host, Domain: stack.Domain, Architecture: engine.arch, Apps: stack.Roles}
	report.Listeners = stack.Listeners
	var checks sync.WaitGroup
	if stack.Domain != "" && !stack.legacyProxy {
		checks.Go(func() { report.Certificate = stack.waitCertificate(ctx, engine.args) })
	}
	if stack.Domain != "" {
		deploymentProgress.Infof("HTTPS route configured · https://%s", stack.Domain)
	}
	addresses, err := stack.addresses(ctx, engine.args)
	checks.Wait()
	if stack.Domain != "" {
		if report.Certificate != nil {
			deploymentProgress.Infof("TLS verified at ingress · %s · expires %s", report.Certificate.Issuer, report.Certificate.Expires.UTC().Format(time.RFC3339))
			if stack.probeNGINX {
				if err := stack.checkReconnectedRoute(ctx, engine.args); err != nil {
					return fmt.Errorf("the release is running but ingress could not reach https://%s/-/ready. Check forj deploy:status and retry forj deploy: %w", stack.Domain, err)
				}
				deploymentProgress.Infof("Verified App readiness through the reconnected HTTPS route")
			}
		} else if !stack.legacyProxy {
			deploymentProgress.Infof("Certificate not verified yet. Check DNS, ports 80 and 443, and forj deploy:status.")
		}
		deploymentProgress.Infof("Check public access with curl -fsS https://%s/-/ready", stack.Domain)
	}
	if err != nil {
		deploymentProgress.Infof("Services are running but %v. Check forj --env production ps", err)
	}
	var forwards []string
	for _, name := range stack.HTTPApps {
		service := stack.Apps[name]["service"]
		if stack.Ingress == "external" {
			if !c.JSON {
				console.Infof("%s · internal HTTP port %s", name, report.Apps[name].InternalPort)
			}
			continue
		}
		if endpoint := addresses[service]; endpoint != "" {
			app := report.Apps[name]
			app.Address = endpoint
			report.Apps[name] = app
			if !c.JSON {
				console.Infof("%s · http://%s (Docker host)", name, endpoint)
			}
			forwards = append(forwards, endpoint)
		}
	}
	report.Tunnel = deploymentTunnel(c.Host, forwards)
	if c.JSON {
		return json.NewEncoder(os.Stdout).Encode(report)
	}
	stack.Listeners.print(os.Stdout)
	for _, name := range plan.apps {
		app := report.Apps[name]
		if app.Address == "" && app.InternalPort == "" {
			console.Infof("%s · %s", name, strings.Join(app.Roles, ", "))
		}
	}
	if report.Tunnel != "" {
		console.Infof("Open locally with %s", report.Tunnel)
	}
	console.Infof("Inspect with forj deploy:status")
	console.Infof("Check the running App with forj --env production about")
	return nil
}

// deploymentLoopback limits suggested forwarding commands to published host-local TCP ports.
func deploymentLoopback(endpoint string) bool {
	addr, port, err := net.SplitHostPort(endpoint)
	n, parseErr := strconv.ParseUint(port, 10, 16)
	return err == nil && addr == "127.0.0.1" && parseErr == nil && n > 0
}

// deploymentTunnel forwards private HTTP ports on a validated SSH target without exposing public listeners.
func deploymentTunnel(host string, endpoints []string) string {
	if host == "" {
		return ""
	}
	args := []string{"ssh", "-N"}
	for _, endpoint := range endpoints {
		if !deploymentLoopback(endpoint) {
			continue
		}
		args = append(args, "-L", endpoint+":"+endpoint)
	}
	if len(args) == 2 {
		return ""
	}
	name, port, custom := strings.Cut(host, ":")
	if custom {
		args = append(args, "-p", port)
	}
	return strings.Join(append(args, name), " ")
}

// activateDeployment keeps the default output short while retaining Docker diagnostics on failure.
func activateDeployment(cmd *exec.Cmd, verbose bool) error {
	if verbose {
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
		return cmd.Run()
	}
	_, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return fmt.Errorf("Compose startup failed: %w\n%s", err, strings.TrimSpace(string(exit.Stderr)))
	}
	return err
}

var deploymentProgress = deploymentConsole()

// deploymentConsole reserves standard output for CI reports while retaining the CLI's progress labels.
func deploymentConsole() *console.Console {
	cfg := console.Config{Stdout: os.Stderr, Stderr: os.Stderr}
	marks := console.DefaultMarks()
	if !console.New(cfg).SupportsUnicode() {
		marks = console.ASCIIMarks()
	}
	labels := clioutput.Labels(marks)
	cfg.Marks = &labels
	return console.New(cfg)
}

type deploymentReport struct {
	Listeners     deploymentListeners            `json:"listeners,omitempty"`
	Certificate   *deploymentCertificate         `json:"certificate,omitempty"`
	Tunnel        string                         `json:"tunnel,omitempty"`
	Revision      string                         `json:"revision,omitempty"`
	SchemaVersion int                            `json:"schema_version"`
	Project       string                         `json:"project"`
	Environment   string                         `json:"environment"`
	Host          string                         `json:"host,omitempty"`
	Domain        string                         `json:"domain,omitempty"`
	Architecture  string                         `json:"architecture"`
	Apps          map[string]deploymentAppReport `json:"apps"`
}

type deploymentAppReport struct {
	InternalPort string   `json:"internal_port,omitempty"`
	Roles        []string `json:"roles"`
	Address      string   `json:"address,omitempty"`
}

const deploymentDir = "deploy/production"
const deploymentHeader = compose.GeneratedHeader

var deploymentSeparators = regexp.MustCompile("[^a-z0-9]+")

// requireDeploymentProject keeps source commands out of unrelated directories.
func requireDeploymentProject() error {
	if _, err := os.Stat(".goforj.yml"); err != nil {
		if os.IsNotExist(err) {
			return errors.New("run this command from the GoForj Project root containing .goforj.yml")
		}
		return err
	}
	return nil
}

// lockDeployment serializes build and activation for callers sharing this checkout.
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

type deploymentTarget struct {
	Publish string
	Ingress string
	Project string
	Host    string
	Domain  string
}

// deploymentDestination preserves a previous SSH selection and protects hand-written bindings.
func deploymentDestination() (deploymentTarget, error) {
	data, err := os.ReadFile(deploymentDir + ".yml")
	if os.IsNotExist(err) {
		return deploymentTarget{}, nil
	}
	if err != nil {
		return deploymentTarget{}, err
	}
	if !strings.HasPrefix(string(data), deploymentHeader) {
		return deploymentTarget{}, errors.New("deploy/production.yml is user-owned, run forj --env production deploy to use it")
	}
	binding, err := compose.ParseBinding(data)
	if err != nil {
		return deploymentTarget{}, fmt.Errorf("%s.yml: %w", deploymentDir, err)
	}
	return deploymentTarget{Ingress: binding.Ingress, Domain: binding.Domain, Project: binding.Project, Host: binding.Host, Publish: binding.Publish}, nil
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
	return writeFileAtomically(ignorePath, []byte("image-*/\n.build-*/\n.env\n"), 0644)
}

// build stages immutable image contexts without replacing a previous release's Compose files.
func (p deploymentPlan) build(ctx context.Context, arch, revision string) (runErr error) {
	dir := filepath.FromSlash(deploymentDir)
	if err := prepareDeploymentDir(dir); err != nil {
		return err
	}
	source, cleanup, err := deploymentBuildSource(ctx, revision)
	if err != nil {
		return err
	}
	defer func() { runErr = errors.Join(runErr, cleanup()) }()
	if source != "" {
		// The revision worktree is disposable. Initialize it once so child builds
		// don't announce temporary keys as a change to the developer's checkout.
		if _, err := envcontract.Initialize(source); err != nil {
			return fmt.Errorf("prepare the temporary build environment for revision %s: %w", revision, err)
		}
	}
	buildPath, removeTool, err := deploymentBuildPath(ctx)
	if err != nil {
		return err
	}
	defer removeTool()
	for _, name := range p.apps {
		deploymentProgress.Actionf("Building %s for linux/%s", name, arch)
		image, err := packageDeploymentApp(ctx, dir, name, arch, source, buildPath)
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
	create, err := needsDeploymentEnvironment()
	if err != nil {
		return err
	}
	var missing map[string]string
	if !create {
		missing, err = p.missingDatabasePasswords(deploymentDir)
		if err != nil {
			return err
		}
	}
	if create != p.createEnv || !maps.Equal(missing, p.newPasswordKeys) {
		return fmt.Errorf("%s/.env changed during the build. Check the file and retry", deploymentDir)
	}
	dir := filepath.FromSlash(deploymentDir)
	if err := p.publish(dir); err != nil {
		return err
	}
	deploymentProgress.Successf("Rendered %s", dir)
	if p.createEnv || len(p.newPasswordKeys) > 0 {
		deploymentProgress.Infof("Back up %s/.env privately. You need it to deploy from another checkout.", deploymentDir)
	}
	return nil
}

// setImage keeps migrations and the long-running service on the same binary and platform.
func (s *deploymentStack) setImage(name, image, arch string) {
	for _, service := range []string{name, "migrate_" + name} {
		if spec, ok := s.Services[service]; ok {
			spec["build"] = image
			spec["platform"] = "linux/" + arch
		}
	}
}

// packageDeploymentApp stages a complete image context before changing the active Compose file.
func packageDeploymentApp(ctx context.Context, dir, name, arch, source, buildPath string) (string, error) {
	stage, err := os.MkdirTemp(dir, ".build-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	executable, err := os.Executable()
	if err != nil {
		return "", err
	}
	contextDir := filepath.Join(stage, "context")
	if err := os.Mkdir(contextDir, 0700); err != nil {
		return "", err
	}
	binary, err := filepath.Abs(filepath.Join(stage, "app"))
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, executable, name, "build", "-o", binary, "-trimpath", "-buildvcs=false", "-tags=timetzdata")
	cmd.Dir = source
	cmd.Env = append(cmd.Environ(), "PATH="+buildPath, "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0")
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("build %s: %w", name, err)
	}
	// Keep the chmod layer out of the final image without requiring BuildKit's COPY --chmod.
	const dockerfile = `FROM alpine:3.23 AS runtime
RUN mkdir -p /data/_data/sqlite /data/storage && chown -R 65532:65532 /data
WORKDIR /data

FROM runtime AS executable
COPY app /app
RUN chmod 0555 /app

FROM runtime
COPY --from=executable /app /app
USER 65532:65532
ENTRYPOINT ["/app"]
`
	return stageDeploymentImage(dir, contextDir, binary, dockerfile)
}

// stageDeploymentImage identifies a portable context by both the binary and its runtime instructions.
func stageDeploymentImage(dir, contextDir, binary, dockerfile string) (string, error) {
	if err := os.Rename(binary, filepath.Join(contextDir, "app")); err != nil {
		return "", err
	}
	binary = filepath.Join(contextDir, "app")
	if err := os.WriteFile(filepath.Join(contextDir, "Dockerfile"), []byte(dockerfile), 0644); err != nil {
		return "", err
	}
	file, err := os.Open(binary)
	if err != nil {
		return "", err
	}
	digest := sha256.New()
	io.WriteString(digest, dockerfile)
	_, err = io.Copy(digest, file)
	file.Close()
	if err != nil {
		return "", err
	}
	image := fmt.Sprintf("image-%x", digest.Sum(nil))
	dest := filepath.Join(dir, image)
	if err := os.Rename(contextDir, dest); err != nil && !os.IsExist(err) {
		return "", err
	}
	return "./" + image, nil
}

// deploymentStack keeps GoForj command routing and Compose services in sync.
type deploymentStack struct {
	Listeners       deploymentListeners `yaml:"-"`
	passwordKeys    map[string]string   // Compose volume to its password variable in the production .env.
	preparedHandoff string
	legacyProxy     bool
	nativeProxy     bool
	probeNGINX      bool
	Migrations      []string                       `yaml:"-"`
	Ingress         string                         `yaml:"-"`
	Roles           map[string]deploymentAppReport `yaml:"-"`
	Domain          string                         `yaml:"-"`
	Networks        map[string]any                 `yaml:"networks,omitempty"`
	Name            string
	Services        map[string]map[string]any
	Volumes         map[string]struct{}
	HTTPApps        []string                     `yaml:"-"`
	Apps            map[string]map[string]string `yaml:"-"`
}

// newDeploymentStack isolates project resources using Compose's project name.
func newDeploymentStack(name string) deploymentStack {
	return deploymentStack{
		Roles:        make(map[string]deploymentAppReport),
		Name:         name,
		Services:     make(map[string]map[string]any),
		Volumes:      make(map[string]struct{}),
		passwordKeys: make(map[string]string),
		Apps:         make(map[string]map[string]string),
	}
}

// addApp keeps enabled roles together so process-local queues continue to work.
func (s *deploymentStack) addApp(app ProjectDescribeApp, c project.Components) {
	service := app.Name
	var roles []string
	if len(app.Runtimes) > 0 {
		roles = append(roles, "http")
	}
	if c.Jobs {
		roles = append(roles, "worker")
	}
	if c.Scheduler {
		roles = append(roles, "scheduler")
	}
	s.Roles[service] = deploymentAppReport{Roles: roles}
	volume := service + "-data"
	s.Volumes[volume] = struct{}{}
	env := map[string]string{"APP_NAME": app.Name, "APP_ENV": "production", "APP_DEBUG": "0", "LIGHTHOUSE_ENABLED": "false"}
	spec := map[string]any{
		"restart": "unless-stopped",
		// Allow the default 30-second App shutdown budget plus process exit time.
		"stop_grace_period": "35s",
		"environment":       env,
		"env_file":          []string{".env"},
		"volumes":           []string{volume + ":/data"},
	}
	if len(app.Runtimes) > 0 {
		s.HTTPApps = append(s.HTTPApps, app.Name)
		port := fmt.Sprint(app.Runtimes[0].DefaultPort)
		env["API_HTTP_HOST"] = "0.0.0.0"
		env["API_HTTP_PORT"] = port
		spec["ports"] = []string{"127.0.0.1::" + port}
		spec["healthcheck"] = map[string]any{"test": []string{"CMD", "/app", "health", "--url", "http://127.0.0.1:" + port, "--fail"}, "interval": "5s", "timeout": "4s", "retries": 6}
	}
	if c.HasDatabase() {
		migration := "migrate_" + service
		s.Migrations = append(s.Migrations, migration)
		s.Services[migration] = map[string]any{
			"command":     []string{"migrate"},
			"environment": env,
			"env_file":    spec["env_file"],
			"volumes":     spec["volumes"],
		}
		spec["depends_on"] = map[string]any{migration: map[string]string{"condition": "service_completed_successfully"}}
		if c.DatabaseSQLite {
			env["DB_DRIVER"] = "sqlite"
			env["DB_DATABASE"] = "/data/_data/sqlite/app.db"
		}
	}
	s.Services[service] = spec
	s.Apps[app.Name] = map[string]string{"service": service, "binary": "/app"}
}

// configureIngress preserves the same services, volumes and environment for any external proxy.
func (s *deploymentStack) configureIngress(ingress string) {
	s.Ingress = ingress
	if ingress != "external" {
		return
	}
	for _, name := range s.HTTPApps {
		service := s.Services[name]
		delete(service, "ports")
		app := s.Roles[name]
		app.InternalPort = service["environment"].(map[string]string)["API_HTTP_PORT"]
		s.Roles[name] = app
		service["expose"] = []string{app.InternalPort}
	}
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
	example := deploymentHeader + "APP_KEY=\nAPP_DIAG_TOKEN=\nAPI_JWT_SECRET_KEY=\n"
	for _, key := range slices.Sorted(maps.Values(s.passwordKeys)) {
		example += key + "=\n"
	}
	if err := writeFileAtomically(filepath.Join(dir, ".env.example"), []byte(example), 0644); err != nil {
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
		if err := writeFileAtomically(filepath.Join(dir, doc.name), append([]byte(deploymentHeader), data...), 0644); err != nil {
			return err
		}
	}
	return nil
}

// bindSource records only the controller-side destination, keeping the portable bundle host-independent.
func (s deploymentStack) bindSource(host string) error {
	files := []string{deploymentDir + "/compose.yaml"}
	if _, err := os.Stat(deploymentDir + "/compose.override.yaml"); err == nil {
		files = append(files, deploymentDir+"/compose.override.yaml")
	}
	binding := map[string]any{"project": s.Name, "files": files, "host": host, "domain": s.Domain, "ingress": s.Ingress, "apps": s.Apps, "migrations": s.Migrations, "env_file": deploymentDir + "/.env"}
	if len(s.Listeners) > 0 {
		binding["publish"] = s.Listeners.spec()
	}
	data, err := yaml.Marshal(binding)
	if err != nil {
		return err
	}
	return writeFileAtomically(deploymentDir+".yml", append([]byte(deploymentHeader), data...), 0644)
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
	deploymentProgress.Actionf("Preparing %s", wireInstallTarget)
	if _, err := installWireIn(ctx, dir); err != nil {
		remove()
		return "", nil, err
	}
	return dir + string(os.PathListSeparator) + path, remove, nil
}
