package forj

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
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
func (c *DeployCmd) resolveTarget(target deploymentTarget) error {
	if len(c.Publish) == 0 && target.Publish != "" {
		if c.Host != "" && c.Host != target.Host {
			return errors.New("the saved ports belong to a different host. Specify --publish for this host or --publish none to deploy without them")
		}
		c.Publish = strings.Split(target.Publish, ",")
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
			return "", nil, fmt.Errorf("cannot connect using %s. Check docker context show and docker info: %w", DeploymentTargetLabel(""), err)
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

// inspectDocker uses one request for platform selection and saved destination verification.
func (c DeployCmd) inspectDocker(ctx context.Context) (deploymentEngine, error) {
	deploymentProgress.Actionf("Checking Docker on %s", DeploymentTargetLabel(c.Host))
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
	if !p.createEnv && len(p.newPasswordKeys) == 0 {
		return nil
	}
	cmd := compose.Docker(ctx, args, "volume", "ls", "--format", `{{.Name}} {{.Label "com.docker.compose.volume"}}`, "--filter", "label=com.docker.compose.project="+p.Name)
	volumes, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("check existing Docker volumes for %s before creating credentials: %w", p.Name, err)
	}
	prefix := p.Name + "_"
	for row := range strings.Lines(strings.TrimSpace(string(volumes))) {
		name, volume, _ := strings.Cut(strings.TrimSpace(row), " ")
		if volume == "" {
			volume = strings.TrimPrefix(name, prefix)
		}
		if err := p.checkVolumeCredentials(volume); err != nil {
			return err
		}
	}

	// A backup restored with docker volume create can lose both Compose labels.
	// Docker's name filter also matches substrings, so require an exact generated name.
	names, err := compose.Docker(ctx, args, "volume", "ls", "-q", "--filter", "name="+prefix).Output()
	if err != nil {
		return fmt.Errorf("check existing Docker volumes for %s before creating credentials: %w", p.Name, err)
	}
	for row := range strings.Lines(string(names)) {
		volume, matched := strings.CutPrefix(strings.TrimSpace(row), prefix)
		if _, planned := p.Volumes[volume]; !matched || !planned {
			continue
		}
		if err := p.checkVolumeCredentials(volume); err != nil {
			return err
		}
	}
	return nil
}

// checkVolumeCredentials protects the whole environment on a fresh checkout. An existing
// file can still gain a password for a new database alongside previously deployed Apps.
func (p deploymentPlan) checkVolumeCredentials(volume string) error {
	if p.createEnv {
		return fmt.Errorf("the host already has data volumes for %s. Restore %s/.env from the original deployment or choose a different Project name for a new stack", p.Name, deploymentDir)
	}
	if key := p.newPasswordKeys[volume]; key != "" {
		return restoreDatabasePassword(key)
	}
	return nil
}

// VerifyDeploymentTarget checks the saved daemon and returns a Compose definition only
// when a portable render would disconnect HTTPS or change published ports.
func VerifyDeploymentTarget(ctx context.Context, binding compose.Binding, operation string) (string, error) {
	history, err := readDeploymentHistory()
	if err != nil {
		return "", err
	}
	start := operation == "up" || operation == "deploy"
	managedStart := start && (binding.Domain != "" || binding.Publish != "" || history.Active.Publish != "")
	if start && !managedStart {
		// A portable render can add public ports to a previously private checkout.
		data, err := os.ReadFile(deploymentDir + "/compose.yaml")
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}
		if bytes.Contains(data, []byte(portProxyLabel+":")) {
			return "", errors.New("the portable bundle publishes ports that are absent from the saved deployment. Run forj deploy from the Project root with the intended --publish set")
		}
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var args []string
	if !managedStart && history.Active.Project == "" && history.Active.Daemon == "" {
		if !start {
			return "", nil
		}
		// A copied binding can still target a Project with live listeners.
		args, err = deploymentDockerArgs(binding.Host)
	} else {
		target := deploymentTarget{Project: binding.Project, Host: binding.Host}
		args, err = target.verifiedDocker(ctx, history.Active)
	}
	if err != nil {
		return "", err
	}
	var manifest string
	if managedStart {
		if binding.Publish != history.Active.Publish {
			return "", errors.New("the saved ports differ from the active release. Run forj deploy from the Project root")
		}
		manifest, err = history.Active.routedManifest(binding.Domain, operation)
		if err != nil {
			return "", err
		}
	}
	if start && binding.Publish == "" {
		// Another checkout can have published ports since this release was recorded.
		if err := checkSavedPorts(ctx, args, binding.Project); err != nil {
			return "", err
		}
	}
	return manifest, nil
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
