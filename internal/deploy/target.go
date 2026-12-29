package deploy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"time"

	"goforj.dev/internal/compose"
	"goforj.dev/internal/provision"
)

// goIngress reports whether the operator explicitly chose a Go proxy for managed HTTPS.
func goIngress(mode string) bool {
	return mode == "native" || mode == "pooled"
}

// resolveTarget requires explicit approval for installation before reading a saved SSH destination.
func (c *Cmd) resolveTarget(target deploymentTarget) error {
	if len(c.Publish) == 0 && target.Publish != "" {
		if c.Host != "" && c.Host != target.Host {
			return errors.New("the saved ports belong to a different host. Specify --publish for this host or --publish none to deploy without them")
		}
		c.Publish = strings.Split(target.Publish, ",")
	}
	if c.Host != "" && c.Host != target.Host && target.Domain != "" {
		if c.Domain == "" && c.Ingress != "loopback" && c.Ingress != "external" {
			return errors.New("the saved domain belongs to a different host. Specify --domain for this host or --ingress loopback to keep HTTP private")
		}
		// An engine choice belongs to one shared proxy, just like the saved domain.
		target.Domain, target.Ingress = "", ""
	}
	if c.Ingress == "" {
		c.Ingress = target.Ingress
	}
	if c.Domain == "" {
		c.Domain = target.Domain
	}
	if goIngress(c.Ingress) && c.Domain == "" {
		return fmt.Errorf("--ingress %[1]s requires a managed domain. Use forj deploy --domain shop.example.com --ingress %[1]s", c.Ingress)
	}
	if c.Ingress == "pooled" && os.Getenv("FORJ_INGRESS_IMAGE") != "" {
		return errors.New("unset FORJ_INGRESS_IMAGE to use the verified --ingress pooled build")
	}
	if c.Ingress == "external" && c.Domain != "" {
		if target.Domain != "" {
			return errors.New("--ingress external cannot be combined with a managed domain. Run forj deploy:unroute to withdraw the saved domain first")
		}
		return errors.New("--ingress external cannot be combined with a managed domain. Use --ingress loopback with --domain")
	}
	var err error
	c.Domain, err = deploymentDomain(c.Domain)
	if err != nil {
		return err
	}
	if c.GrantDockerAccess && !c.Provision {
		return errors.New("--grant-docker-access requires --provision")
	}
	if c.Provision && c.Host == "" {
		return errors.New("specify --host USER@HOST explicitly when using --provision")
	}
	if c.Host == "" {
		c.Host = target.Host
	}
	if c.Host != "" {
		if _, err := provision.SSHArgs(c.Host); err != nil {
			return err
		}
	}
	return nil
}

// checkDeploymentCompose checks the local CLI before the guided flow can install anything remotely.
func checkDeploymentCompose(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, "docker", "compose", "version", "--short")
	cmd.Env = compose.Environment(true)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("install the Docker CLI with Compose on this machine and check docker compose version: %w", err)
	}
	return nil
}

// deploymentEngine pins the build architecture and records which daemon accepted the release.
type deploymentEngine struct {
	args []string
	arch string
	id   string
}

// deploymentDockerArgs keeps host checks on the same daemon as the selected release.
func deploymentDockerArgs(host string) ([]string, error) {
	if host == "" {
		return nil, nil
	}
	if _, err := provision.SSHArgs(host); err != nil {
		return nil, err
	}
	return []string{"--host", "ssh://" + host}, nil
}

// deploymentDockerInfo keeps the destination and recovery advice consistent for deploys and saved commands.
func deploymentDockerInfo(ctx context.Context, host, format string) (string, []string, error) {
	args, err := deploymentDockerArgs(host)
	if err != nil {
		return "", nil, err
	}
	info := compose.Docker(ctx, args, "info", "--format", format)
	raw, err := info.Output()
	if errors.Is(err, exec.ErrNotFound) {
		return "", nil, fmt.Errorf("install the Docker CLI with Compose on this machine and check docker compose version: %w", err)
	}
	if err != nil {
		if host == "" {
			return "", nil, fmt.Errorf("cannot connect using %s. Check docker context show and docker info: %w", deploymentDockerChoice(ctx, host), err)
		}
		// Only explicit SSH targets run without the user's Docker endpoint overrides.
		var exit *exec.ExitError
		if errors.As(err, &exit) && strings.TrimSpace(string(exit.Stderr)) != "" {
			err = fmt.Errorf("%w: %s", err, strings.TrimSpace(string(exit.Stderr)))
		}
		return "", nil, fmt.Errorf("cannot reach Docker on %s. Inspect the host with forj host:provision %s --dry-run: %w", host, host, err)
	}
	return strings.TrimSpace(string(raw)), args, nil
}

// reportDestination names the selected host once, including when provisioning already announced it.
func (c Cmd) reportDestination(ctx context.Context, saved, guided bool) {
	if c.Host != "" && (guided || c.Provision) {
		return
	}
	target := deploymentDockerChoice(ctx, c.Host)
	if saved {
		deploymentProgress.Actionf("Checking %s from %s.yml", target, deploymentDir)
	} else {
		deploymentProgress.Actionf("Checking %s", target)
	}
}

// inspectDocker uses one request for platform selection and saved destination verification.
func (c Cmd) inspectDocker(ctx context.Context) (deploymentEngine, error) {
	raw, args, err := deploymentDockerInfo(ctx, c.Host, "{{.Architecture}} {{.ID}}")
	engine := deploymentEngine{args: args}
	if err != nil {
		return engine, err
	}
	fields := strings.Fields(raw)
	if len(fields) != 2 {
		return engine, errors.New("Docker did not report architecture and daemon ID")
	}
	engine.id = fields[1]
	switch fields[0] {
	case "x86_64", "amd64":
		engine.arch = "amd64"
	case "aarch64", "arm64":
		engine.arch = "arm64"
	default:
		return engine, fmt.Errorf("unsupported Docker architecture %q", fields[0])
	}
	return engine, nil
}

// checkExistingVolumes runs under the host lock so a second checkout cannot silently rotate
// credentials for a stack that already has data, even after Compose has removed its containers.
func (p deploymentPlan) checkExistingVolumes(ctx context.Context, args []string) error {
	if !p.createEnv && len(p.newPasswordKeys) == 0 && len(p.volumeIDs) == 0 && !p.hasDatabaseVolumes() {
		return nil
	}
	cmd := compose.Docker(ctx, args, "volume", "ls", "--format", `{{.Name}} {{.Label "com.docker.compose.volume"}}|{{.Label "dev.goforj.volume"}}`, "--filter", "label=com.docker.compose.project="+p.Name)
	volumes, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("check existing Docker volumes for %s: %w", p.Name, err)
	}
	prefix := p.Name + "_"
	checked := make(map[string]bool)
	for row := range strings.Lines(strings.TrimSpace(string(volumes))) {
		spec, owner, _ := strings.Cut(strings.TrimSpace(row), "|")
		name, volume, _ := strings.Cut(spec, " ")
		if volume == "" {
			volume = strings.TrimPrefix(name, prefix)
		}
		if err := p.checkVolumeCredentials(volume, owner); err != nil {
			return err
		}
		if err := p.checkDatabaseVolume(ctx, args, name, volume); err != nil {
			return err
		}
		checked[name] = true
	}

	// Restore tools may preserve the GoForj identifier but lose Compose's labels.
	// Docker's name filter also matches substrings, so require an exact generated name.
	names, err := compose.Docker(ctx, args, "volume", "ls", "--filter", "name="+prefix, "--format", `{{.Name}}|{{.Label "dev.goforj.volume"}}`).Output()
	if err != nil {
		return fmt.Errorf("check existing Docker volumes for %s: %w", p.Name, err)
	}
	for row := range strings.Lines(string(names)) {
		name, owner, _ := strings.Cut(strings.TrimSpace(row), "|")
		volume, matched := strings.CutPrefix(name, prefix)
		if _, planned := p.Volumes[volume]; !matched || !planned || checked[name] {
			continue
		}
		if err := p.checkVolumeCredentials(volume, owner); err != nil {
			return err
		}
		if err := p.checkDatabaseVolume(ctx, args, name, volume); err != nil {
			return err
		}
	}
	return nil
}

// checkVolumeCredentials protects the whole environment on a fresh checkout. An existing
// file can still gain a password for a new database alongside previously deployed Apps.
func (p deploymentPlan) checkVolumeCredentials(volume, owner string) error {
	if p.createEnv || p.volumeID(volume) != "" && p.volumeID(volume) != owner {
		return fmt.Errorf("the host already has data volumes for %s. Restore %s/.env from the original deployment or choose a different Project name for a new stack", p.Name, deploymentDir)
	}
	if key := p.newPasswordKeys[volume]; key != "" {
		return restoreDatabasePassword(key)
	}
	return nil
}

// verifyTarget returns the release verified against the selected daemon, if this checkout has one.
func verifyTarget(ctx context.Context, binding compose.Binding, operation string) (*deploymentRelease, error) {
	return savedDeployment(ctx, binding, operation, nil, nil)
}

// operateSaved serializes service changes with source deployments and portable renders.
func operateSaved(ctx context.Context, binding compose.Binding, operation string, pinned *deploymentRelease, activate func(string) error) error {
	// A source checkout can render a new bundle during startup. Acquire the same
	// checkout lock as deploy before inspecting history, then take the host lock.
	if _, err := os.Stat(".goforj.yml"); err == nil {
		unlock, err := lockDeployment()
		if err != nil {
			return err
		}
		defer unlock()
	} else if !os.IsNotExist(err) {
		return err
	}
	_, err := savedDeployment(ctx, binding, operation, pinned, activate)
	return err
}

// savedDeployment verifies daemon identity before any mutation, including taking the host lock.
func savedDeployment(ctx context.Context, binding compose.Binding, operation string, pinned *deploymentRelease, activate func(string) error) (_ *deploymentRelease, runErr error) {
	history, err := readDeploymentHistory()
	if err != nil {
		return nil, err
	}
	if pinned != nil && !reflect.DeepEqual(*pinned, history.Active) {
		return nil, errors.New("the saved release changed. Exit and reopen the deployment console")
	}
	start := operation == "up"
	managedStart := start && (binding.Domain != "" || binding.Publish != "" || history.Active.Publish != "")
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var args []string
	if !managedStart && history.Active.Project == "" && history.Active.Daemon == "" {
		if !changesStack(operation) {
			return nil, nil
		}
		if !start {
			return nil, errors.New("no matching release in this checkout. Use the checkout that deployed this Project")
		}
		// A copied binding can still target a Project with live listeners.
		args, err = deploymentDockerArgs(binding.Host)
	} else {
		target := deploymentTarget{Project: binding.Project, Host: binding.Host}
		args, err = target.verifiedDocker(ctx, history.Active)
	}
	if err != nil {
		return nil, err
	}
	if !changesStack(operation) {
		return &history.Active, nil
	}
	var privateManifest []byte
	if start && !managedStart {
		// A portable render can add public ports to a previously private checkout.
		privateManifest, err = os.ReadFile(binding.Files[0])
		if err != nil && (!os.IsNotExist(err) || history.Active.Manifest == "") {
			return nil, err
		}
		if bytes.Contains(privateManifest, []byte(portProxyLabel+":")) {
			return nil, errors.New("the portable bundle publishes ports that are absent from the saved deployment. Run forj deploy from the Project root with the intended --publish set")
		}
	}
	if activate != nil {
		unlock, err := lockDeploymentHost(ctx, args, binding.Project)
		if err != nil {
			return nil, err
		}
		defer func() { runErr = errors.Join(runErr, unlock()) }()
	}
	if !start {
		// A portable render can describe a different set of services. Control the
		// existing containers without requiring the original build files on disk.
		if err := history.Active.verifyLive(ctx, args); err != nil {
			return nil, err
		}
		if activate != nil {
			return nil, activate(history.Active.Manifest)
		}
		return &history.Active, nil
	}
	var manifest string
	if managedStart || history.Active.Manifest != "" {
		if binding.Publish != history.Active.Publish {
			return nil, errors.New("the saved ports differ from the active release. Run forj deploy from the Project root")
		}
		manifest, err = history.Active.routedManifest(binding.Domain)
		if err != nil {
			return nil, err
		}
	}
	if binding.Publish == "" {
		// Another checkout can have published ports since this release was recorded.
		if err := checkSavedPorts(ctx, args, binding.Project); err != nil {
			return nil, err
		}
	}
	if binding.Domain == "" {
		if err := checkPrivateRoute(ctx, args, binding.Project); err != nil {
			return nil, err
		}
	}
	if !managedStart && len(history.Active.Apps) == 0 {
		// A copied private binding may have no local history. Its bundle still
		// identifies the services that up would replace on this host.
		err = checkBundleControls(ctx, args, binding.Project, privateManifest)
	} else {
		err = history.Active.verifyLive(ctx, args)
	}
	if err != nil {
		return nil, err
	}
	if binding.EnvFile == deploymentDir+"/.env" {
		volumeManifest := manifest
		if volumeManifest == "" {
			volumeManifest = string(privateManifest)
		}
		if err := checkBundleVolumes(ctx, args, binding.Project, deploymentDir, volumeManifest); err != nil {
			return nil, err
		}
	}
	if activate != nil {
		return nil, activate(manifest)
	}
	return &history.Active, nil
}

// checkDaemon prevents context or SSH alias changes from redirecting a saved deployment.
func (t deploymentTarget) checkDaemon(id, saved string) error {
	if id != "" && id == saved {
		return nil
	}
	if t.Host != "" {
		return fmt.Errorf("Docker daemon differs from the saved deployment. Check the SSH destination %s before retrying", t.Host)
	}
	return errors.New("Docker daemon differs from the saved deployment. Check docker context show and DOCKER_HOST before retrying")
}

// verifiedDocker checks the daemon before a saved release is used for inspection or changes.
// Docker contexts and SSH aliases can point at a different server between invocations.
func (t deploymentTarget) verifiedDocker(ctx context.Context, release deploymentRelease) ([]string, error) {
	if t.Project == "" || t.Project != release.Project {
		return nil, errors.New("no matching release in this checkout, run forj deploy first")
	}
	id, args, err := deploymentDockerInfo(ctx, t.Host, "{{.ID}}")
	if err != nil {
		return nil, err
	}
	return args, t.checkDaemon(id, release.Daemon)
}

// verifyListenerTarget prevents unattended events from treating a render-only checkout as a deployment.
func verifyListenerTarget(ctx context.Context) error {
	if _, err := os.Stat(deploymentDir + "/.env"); err != nil {
		return fmt.Errorf("run forj deploy first in the dedicated checkout: %w", err)
	}
	target, err := deploymentDestination()
	if err != nil {
		return err
	}
	history, err := readDeploymentHistory()
	if err != nil {
		return err
	}
	_, err = target.verifiedDocker(ctx, history.Active)
	return err
}
