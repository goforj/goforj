package forj

import (
	"context"
	"crypto/rand"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// lockDeploymentHost coordinates independent checkouts through the target daemon.
// Docker reuses an existing named volume without replacing its creation labels.
func lockDeploymentHost(ctx context.Context, dockerArgs []string, project string) (func() error, error) {
	name := "forj-deploy-lock-" + project
	const label = "dev.goforj.deploy.owner"
	owner := rand.Text()
	run := func(ctx context.Context, args ...string) (string, error) {
		base := append(dockerArgs, "volume")
		cmd := exec.CommandContext(ctx, "docker", append(base, args...)...)
		output, err := cmd.Output()
		if err != nil {
			return "", fmt.Errorf("deployment lock %s on target Docker host (%s): %w", name, args[0], err)
		}
		return strings.TrimSpace(string(output)), nil
	}
	if _, err := run(ctx, "create", "--label", label+"="+owner, name); err != nil {
		return nil, err
	}
	check := func(ctx context.Context) error {
		current, err := run(ctx, "inspect", "--format", `{{index .Labels "dev.goforj.deploy.owner"}}`, name)
		if err != nil {
			return err
		}
		if current != owner {
			return fmt.Errorf("deployment lock %s is held on the target Docker host, check for another deployment before retrying", name)
		}
		return nil
	}
	if err := check(ctx); err != nil {
		return nil, err
	}
	return func() error {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		if err := check(cleanup); err != nil {
			return err
		}
		_, err := run(cleanup, "rm", name)
		return err
	}, nil
}
