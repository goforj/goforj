package deploy

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"goforj.dev/internal/compose"
	"goforj.dev/internal/deploy/hoststate"
)

// deploymentSignals lets an approved operation unwind its host lock and recover
// the previous release. Prompts keep the terminal's normal interrupt behavior.
func deploymentSignals(ctx context.Context) (context.Context, context.CancelFunc) {
	return signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
}

// lockOperation limits lock metadata to non-sensitive operation categories.
type lockOperation string

const (
	lockDeploy   lockOperation = "deploy"
	lockRollback lockOperation = "rollback"
	lockUnroute  lockOperation = "unroute"
	lockRuntime  lockOperation = "runtime"
	lockBundle   lockOperation = "bundle"
)

// safeName excludes arbitrary label contents from operator diagnostics.
func (o lockOperation) safeName() string {
	switch o {
	case lockDeploy, lockRollback, lockUnroute, lockRuntime, lockBundle:
		return string(o)
	default:
		return "unknown"
	}
}

// githubRunID accepts only a positive, numeric run identifier from either
// GitHub Actions or a Docker volume. Never print arbitrary host metadata.
func githubRunID(value string) string {
	id, err := strconv.ParseUint(value, 10, 64)
	if err != nil || id == 0 {
		return ""
	}
	return strconv.FormatUint(id, 10)
}

// lockDeploymentHost coordinates independent checkouts through the target daemon.
// Docker reuses an existing named volume without replacing its creation labels.
func lockDeploymentHost(ctx context.Context, dockerArgs []string, project string, operation lockOperation) (func() error, error) {
	name := "forj-deploy-lock-" + project
	const label = "dev.goforj.deploy.owner"
	owner := rand.Text()
	run := func(ctx context.Context, args ...string) (string, error) {
		cmd := compose.Docker(ctx, dockerArgs, append([]string{"volume"}, args...)...)
		output, err := cmd.Output()
		if args[0] != "inspect" {
			err = dockerChangeResult(ctx, cmd, err, nil)
		}
		if err != nil {
			return "", fmt.Errorf("deployment lock %s on target Docker host (%s): %w", name, args[0], err)
		}
		return strings.TrimSpace(string(output)), nil
	}
	held := errors.New("deployment lock held")
	check := func(ctx context.Context) error {
		current, err := run(ctx, "inspect", "--format", `{{index .Labels "dev.goforj.deploy.owner"}}|{{index .Labels "dev.goforj.deploy.operation"}}|{{.CreatedAt}}|{{index .Labels "dev.goforj.deploy.github-run"}}`, name)
		if err != nil {
			return err
		}
		parts := strings.SplitN(current, "|", 4)
		if parts[0] != owner {
			category, created := "unknown", "unknown"
			if len(parts) >= 3 {
				category = lockOperation(parts[1]).safeName()
				if timestamp, err := time.Parse(time.RFC3339Nano, parts[2]); err == nil {
					created = timestamp.UTC().Format(time.RFC3339)
				}
			}
			var runHint string
			if len(parts) == 4 {
				if id := githubRunID(parts[3]); id != "" {
					runHint = ", GitHub Actions run " + id
				}
			}
			return fmt.Errorf("%w on the target Docker host (operation: %s, created: %s%s). Inspect with docker volume inspect %s on that host. Confirm the owning operation has stopped before removing it with docker volume rm %s. Never rely on lock age alone", held, category, created, runHint, name, name)
		}
		return nil
	}
	unlock := func() error {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		if err := check(cleanup); err != nil {
			return err
		}
		_, err := run(cleanup, "rm", name)
		return err
	}
	create := []string{"create", "--label", label + "=" + owner, "--label", "dev.goforj.deploy.operation=" + operation.safeName()}
	if id := githubRunID(os.Getenv("GITHUB_RUN_ID")); id != "" && os.Getenv("GITHUB_ACTIONS") == "true" {
		create = append(create, "--label", "dev.goforj.deploy.github-run="+id)
	}
	_, err := run(ctx, append(create, name)...)
	if errors.Is(err, errDockerExitUnconfirmed) {
		return nil, fmt.Errorf("deployment lock creation is unconfirmed. Verify Docker has finished before removing %s: %w", name, err)
	}
	if err == nil {
		err = check(ctx)
	}
	if err == nil {
		return unlock, nil
	}
	// Docker can create the volume even when the client loses the create
	// or inspect response. Cleanup independently verifies our owner label.
	if !errors.Is(err, held) {
		if cleanupErr := unlock(); cleanupErr != nil && !errors.Is(cleanupErr, held) {
			return nil, errors.Join(err, fmt.Errorf("check deployment lock cleanup: %w", cleanupErr))
		}
	}
	return nil, err
}

// unlock keeps other clients out until daemon-side writes have stopped.
func (h *hostDeployment) unlock(runErr error, unlock func() error) error {
	return unlockDeployment(h.project, runErr, unlock)
}

// unlockDeployment keeps portable and managed writers under the same completion policy.
func unlockDeployment(project string, runErr error, unlock func() error) error {
	if errors.Is(runErr, errDockerExitUnconfirmed) {
		return fmt.Errorf("kept forj-deploy-lock-%s. Inspect services with docker ps -a --filter label=com.docker.compose.project=%s on the target host. Verify Docker has finished before removing the lock: %w", project, project, runErr)
	}
	if errors.Is(runErr, errAppExitUnconfirmed) {
		return fmt.Errorf("kept forj-deploy-lock-%s. Check running commands on the host before clearing this lock: %w", project, runErr)
	}
	if errors.Is(runErr, hoststate.ErrCleanupUnconfirmed) {
		return fmt.Errorf("kept the deployment lock for %s until helper cleanup can be verified: %w", project, runErr)
	}
	return errors.Join(runErr, unlock())
}

// deploymentOutcomeUnconfirmed keeps delivery claims for writes whose completion still needs reconciliation.
func deploymentOutcomeUnconfirmed(err error) bool {
	return errors.Is(err, errDockerExitUnconfirmed) || errors.Is(err, errAppExitUnconfirmed) ||
		errors.Is(err, hoststate.ErrCleanupUnconfirmed) || errors.Is(err, errDeploymentResultUnconfirmed) ||
		errors.Is(err, compose.ErrMigrationUnconfirmed)
}
