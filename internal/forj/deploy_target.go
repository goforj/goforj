package forj

import (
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

// resolveTarget requires explicit approval for installation before reading a saved SSH destination.
func (c *DeployCmd) resolveTarget(target deploymentTarget) error {
	if c.Ingress == "" {
		c.Ingress = target.Ingress
	}
	if c.Domain == "" {
		c.Domain = target.Domain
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

// inspectDocker uses one request for platform selection and saved destination verification.
func (c DeployCmd) inspectDocker(ctx context.Context) (deploymentEngine, error) {
	var engine deploymentEngine
	if c.Host != "" {
		engine.args = []string{"--host", "ssh://" + c.Host}
	}
	deploymentProgress.Actionf("Checking Docker on %s", c.destination())
	info := compose.Docker(ctx, engine.args, "info", "--format", "{{.Architecture}} {{.ID}}")
	info.Stderr = os.Stderr
	raw, err := info.Output()
	if err != nil {
		if c.Host == "" {
			return engine, fmt.Errorf("cannot reach Docker in the active context, check docker info: %w", err)
		}
		return engine, fmt.Errorf("cannot reach Docker on %s, inspect the host with forj host:provision %s --dry-run: %w", c.Host, c.Host, err)
	}
	fields := strings.Fields(string(raw))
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
	if p.createEnv && strings.TrimSpace(string(volumes)) != "" {
		return fmt.Errorf("the host already has data volumes for %s. Restore %s/.env from the original deployment or choose a different Project name for a new stack", p.Name, deploymentDir)
	}
	for row := range strings.Lines(string(volumes)) {
		name, volume, _ := strings.Cut(strings.TrimSpace(row), " ")
		if volume == "" {
			volume = strings.TrimPrefix(name, p.Name+"_")
		}
		if key := p.newPasswordKeys[volume]; key != "" {
			return restoreDatabasePassword(key)
		}
	}
	return nil
}

// VerifyDeploymentTarget checks the saved daemon and returns a Compose definition only
// when using the portable file for up would disconnect the managed HTTPS route.
func VerifyDeploymentTarget(ctx context.Context, binding compose.Binding, operation string) (string, error) {
	history, err := readDeploymentHistory()
	if err != nil {
		return "", err
	}
	managedStart := binding.Domain != "" && (operation == "up" || operation == "deploy")
	if !managedStart && history.Active.Project == "" && history.Active.Daemon == "" {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	target := deploymentTarget{Project: binding.Project, Host: binding.Host}
	if _, err := target.verifiedDocker(ctx, history.Active); err != nil {
		return "", err
	}
	if !managedStart {
		return "", nil
	}
	return history.Active.routedManifest(binding.Domain, operation)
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
	var args []string
	if t.Host != "" {
		if _, err := provision.SSHArgs(t.Host); err != nil {
			return nil, err
		}
		args = []string{"--host", "ssh://" + t.Host}
	}
	id, err := proxyDocker(ctx, args, "info", "--format", "{{.ID}}")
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
