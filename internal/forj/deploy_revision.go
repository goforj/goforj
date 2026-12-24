package forj

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
)

var deploymentCommit = regexp.MustCompile("^(?:[0-9a-f]{40}|[0-9a-f]{64})$")

// verifyDeploymentRevision keeps CI from releasing a different checkout than the one its build tested.
func verifyDeploymentRevision(ctx context.Context, revision string) error {
	if revision == "" {
		return nil
	}
	if !deploymentCommit.MatchString(revision) {
		return errors.New("--revision requires a full lowercase Git commit ID")
	}
	head, err := exec.CommandContext(ctx, "git", "rev-parse", "--verify", "HEAD").Output()
	if err != nil {
		return fmt.Errorf("read deployment revision: %w", err)
	}
	actual := strings.TrimSpace(string(head))
	if actual != revision {
		return fmt.Errorf("checkout is at %s, expected %s", actual, revision)
	}
	changes, err := exec.CommandContext(ctx, "git", "status", "--porcelain", "-z", "--untracked-files=all", "--", ".").Output()
	if err != nil {
		return fmt.Errorf("check deployment checkout: %w", err)
	}
	for _, change := range strings.Split(string(changes), "\x00") {
		switch change {
		case "", "?? deploy/production.yml", "?? deploy/production/.gitignore", "?? deploy/production/.env", "?? deploy/production/.env.example", "?? deploy/production/compose.yaml", "?? deploy/production/forj.deploy.yml", "?? _data/forj/production.lock", "?? _data/forj/production-releases.json":
			continue
		}

		return errors.New("deployment source has local changes, use a clean checkout of the tested revision")
	}
	return nil
}
