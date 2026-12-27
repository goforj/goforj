package deploy

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"

	"goforj.dev/internal/compose"
)

// lockDeploymentHost coordinates independent checkouts through the target daemon.
// Docker reuses an existing named volume without replacing its creation labels.
func lockDeploymentHost(ctx context.Context, dockerArgs []string, project string) (func() error, error) {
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
	if _, err := run(ctx, "create", "--label", label+"="+owner, name); err != nil {
		return nil, err
	}
	held := fmt.Errorf("deployment lock %s is held on the target Docker host, check for another deployment before retrying", name)
	check := func(ctx context.Context) error {
		current, err := run(ctx, "inspect", "--format", `{{index .Labels "dev.goforj.deploy.owner"}}`, name)
		if err != nil {
			return err
		}
		if current != owner {
			return held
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
	if err := check(ctx); err != nil {
		// A lost inspect response after create can strand our lock. Cleanup
		// checks ownership again with an independent timeout before removal.
		if err != held {
			if cleanupErr := unlock(); cleanupErr != nil {
				return nil, errors.Join(err, fmt.Errorf("check deployment lock cleanup: %w", cleanupErr))
			}
		}
		return nil, err
	}
	return unlock, nil
}
