package forj

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"goforj.dev/command"
	"goforj.dev/console"
	"goforj.dev/internal/provision"
)

const releaseHistoryPath = "_data/forj/production-releases.json"

// deploymentRelease stores generated descriptors only. Credentials remain in the operator's environment.
type deploymentRelease struct {
	Revision   string `json:",omitempty"`
	DeployedAt string `json:",omitempty"`
	Daemon     string
	Project    string
	Domain     string
	Ingress    string
	Manifest   string
	Binding    string
	Inputs     string
	Apps       []string
	Migrates   bool
}

type deploymentHistory struct {
	Active   deploymentRelease
	Previous deploymentRelease
}

// readDeploymentHistory rejects corrupt state before attempting a replacement.
func readDeploymentHistory() (deploymentHistory, error) {
	var history deploymentHistory
	data, err := os.ReadFile(releaseHistoryPath)
	if os.IsNotExist(err) {
		return history, nil
	}
	if err != nil {
		return history, err
	}
	if err := json.Unmarshal(data, &history); err != nil {
		return history, fmt.Errorf("read %s: %w", releaseHistoryPath, err)
	}
	return history, nil
}

// record preserves the previous distinct release across no-change deploys.
func (h deploymentHistory) record(next deploymentRelease) error {
	if h.Active.Manifest != next.Manifest || h.Active.Inputs != next.Inputs || h.Active.Daemon != next.Daemon {
		h.Previous = h.Active
	}
	next.DeployedAt = time.Now().UTC().Format(time.RFC3339)
	h.Active = next
	data, err := json.Marshal(h)
	if err != nil {
		return err
	}
	return writeFileAtomically(releaseHistoryPath, data, 0600)
}

// releaseInputs detects manual changes without saving copies of credentials or overrides.
func releaseInputs() (string, error) {
	hash := sha256.New()
	for _, name := range []string{".env", "compose.override.yaml"} {
		data, err := os.ReadFile(filepath.Join(deploymentDir, name))
		if name == "compose.override.yaml" && os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		fmt.Fprintf(hash, "%s:%d:", name, len(data))
		hash.Write(data)
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

// release captures exactly the generated inputs that will be handed to Compose.
func (s deploymentStack) release(daemon string) (deploymentRelease, error) {
	r := deploymentRelease{Daemon: daemon, Project: s.Name, Domain: s.Domain, Ingress: s.Ingress}
	for name := range s.Apps {
		r.Apps = append(r.Apps, name)
	}
	slices.Sort(r.Apps)
	for name := range s.Services {
		if strings.HasPrefix(name, "migrate_") {
			r.Migrates = true
		}
	}
	for name, field := range map[string]*string{"compose.yaml": &r.Manifest, "forj.deploy.yml": &r.Binding} {
		data, err := os.ReadFile(filepath.Join(deploymentDir, name))
		if err != nil {
			return r, err
		}
		*field = string(data)
	}
	var err error
	r.Inputs, err = releaseInputs()
	return r, err
}

// compatible limits automatic recovery to replacements with the same schema, topology and operator inputs.
func (r deploymentRelease) compatible(next deploymentRelease) bool {
	return r.Daemon != "" && r.Daemon == next.Daemon && r.Project == next.Project && r.Domain == next.Domain && r.Ingress == next.Ingress &&
		!r.Migrates && !next.Migrates && r.Inputs == next.Inputs && slices.Equal(r.Apps, next.Apps) &&
		strings.HasPrefix(r.Manifest, deploymentHeader) && strings.HasPrefix(r.Binding, deploymentHeader)
}

// restore uses the saved build contexts so a broken checkout cannot prevent recovery.
func (r deploymentRelease) restore(ctx context.Context, cmd *exec.Cmd, verbose bool) error {
	for name, body := range map[string]string{"compose.yaml": r.Manifest, "forj.deploy.yml": r.Binding} {
		if err := writeFileAtomically(filepath.Join(deploymentDir, name), []byte(body), 0644); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	retry := exec.CommandContext(ctx, cmd.Path, "deploy")
	retry.Env, retry.Dir = cmd.Env, cmd.Dir
	return activateDeployment(retry, verbose)
}

// activate returns the original failure even when the last healthy release recovers.
func (h deploymentHistory) activate(ctx context.Context, cmd *exec.Cmd, next deploymentRelease, verbose bool) error {
	err := activateDeployment(cmd, verbose)
	if err == nil || !h.Active.compatible(next) || ctx.Err() != nil {
		return err
	}
	deploymentProgress.Actionf("Restoring the last healthy release of %s", next.Project)
	if recovery := h.Active.restore(ctx, cmd, verbose); recovery != nil {
		return errors.Join(err, fmt.Errorf("restore last healthy release: %w", recovery))
	}
	return fmt.Errorf("%w\nRestored the last healthy release of %s", err, next.Project)
}

// DeployRollbackCmd reactivates the prior compatible release from the current checkout.
type DeployRollbackCmd struct{}

// Define keeps release recovery separate from rebuilding current source.
func (c *DeployRollbackCmd) Define(cmd *command.Command) {
	cmd.Name("deploy:rollback").Summary("Restore the previous compatible deployment on the saved Docker host")
}

// Run checks daemon identity before changing the local binding or starting services.
func (c *DeployRollbackCmd) Run(ctx context.Context) (runErr error) {
	unlock, err := lockDeployment()
	if err != nil {
		return err
	}
	defer unlock()
	history, err := readDeploymentHistory()
	if err != nil {
		return err
	}
	if !history.Previous.compatible(history.Active) {
		return errors.New("no compatible previous release for this target, automatic rollback excludes migrations and configuration changes")
	}
	target, err := deploymentDestination()
	if err != nil {
		return err
	}
	inputs, err := releaseInputs()
	if err != nil {
		return err
	}
	if inputs != history.Active.Inputs || target.Domain != history.Active.Domain || target.Ingress != history.Active.Ingress || target.Project != history.Active.Project {
		return errors.New("deployment inputs changed since the last successful deployment")
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, executable, "deploy")
	cmd.Dir = deploymentDir
	info := exec.CommandContext(ctx, "docker", "info", "--format", "{{.ID}}")
	var dockerArgs []string
	if target.Host != "" {
		if _, err := provision.SSHArgs(target.Host); err != nil {
			return err
		}
		cmd.Env = append(os.Environ(), "DOCKER_CONTEXT=", "DOCKER_HOST=ssh://"+target.Host)
		info.Env = cmd.Env
		dockerArgs = []string{"--host", "ssh://" + target.Host}
	}
	id, err := info.Output()
	if err != nil {
		return fmt.Errorf("check rollback target: %w", err)
	}
	if strings.TrimSpace(string(id)) != history.Active.Daemon {
		return errors.New("Docker daemon differs from the saved deployment")
	}
	releaseLock, err := lockDeploymentHost(ctx, dockerArgs, target.Project)
	if err != nil {
		return err
	}
	defer func() { runErr = errors.Join(runErr, releaseLock()) }()
	console.Actionf("Restoring %s", target.Project)
	if err := history.Previous.restore(ctx, cmd, false); err != nil {
		return errors.Join(err, history.Active.restore(ctx, cmd, false))
	}
	if err := history.record(history.Previous); err != nil {
		return err
	}
	console.Successf("Restored %s", target.Project)
	return nil
}
