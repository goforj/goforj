package deploy

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"goforj.dev/internal/compose"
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

// lockDeploymentHost coordinates independent checkouts through the target daemon.
// Docker reuses an existing named volume without replacing its creation labels.
func lockDeploymentHost(ctx context.Context, dockerArgs []string, project string, operation lockOperation) (func() error, error) {
	name := "forj-deploy-lock-" + project
	const label = "dev.goforj.deploy.owner"
	owner := rand.Text()
	run := func(ctx context.Context, args ...string) (string, error) {
		cmd := compose.Docker(ctx, dockerArgs, append([]string{"volume"}, args...)...)
		output, err := cmd.Output()
		if err != nil {
			return "", fmt.Errorf("deployment lock %s on target Docker host (%s): %w", name, args[0], err)
		}
		return strings.TrimSpace(string(output)), nil
	}
	held := errors.New("deployment lock held")
	check := func(ctx context.Context) error {
		current, err := run(ctx, "inspect", "--format", `{{index .Labels "dev.goforj.deploy.owner"}}|{{index .Labels "dev.goforj.deploy.operation"}}|{{.CreatedAt}}`, name)
		if err != nil {
			return err
		}
		parts := strings.SplitN(current, "|", 3)
		if parts[0] != owner {
			category, created := "unknown", "unknown"
			if len(parts) == 3 {
				category = lockOperation(parts[1]).safeName()
				if timestamp, err := time.Parse(time.RFC3339Nano, parts[2]); err == nil {
					created = timestamp.UTC().Format(time.RFC3339)
				}
			}
			return fmt.Errorf("%w: %s on the target Docker host (operation: %s, created: %s). Inspect with docker volume inspect %s on that same target. Confirm the owning operation has stopped before manually removing this lock with docker volume rm %s; lock age alone does not establish that it is stale", held, name, category, created, name, name)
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
	_, err := run(ctx, "create", "--label", label+"="+owner, "--label", "dev.goforj.deploy.operation="+operation.safeName(), name)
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
