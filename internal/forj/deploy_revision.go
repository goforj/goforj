package forj

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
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
	return checkDeploymentChanges(ctx)
}

// checkDeploymentChanges keeps generated release metadata separate from uncommitted source.
func checkDeploymentChanges(ctx context.Context) error {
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

// deploymentBuildSource isolates generated OpenAPI and frontend files from the checkout checked before activation.
func deploymentBuildSource(ctx context.Context, revision string) (string, func() error, error) {
	if revision == "" {
		return "", func() error { return nil }, nil
	}
	prefix, err := exec.CommandContext(ctx, "git", "rev-parse", "--show-prefix").Output()
	if err != nil {
		return "", nil, fmt.Errorf("locate deployment project: %w", err)
	}
	dir, err := os.MkdirTemp("", "forj-release-")
	if err != nil {
		return "", nil, err
	}
	tree := filepath.Join(dir, "source")
	if out, err := exec.CommandContext(ctx, "git", "worktree", "add", "--quiet", "--detach", tree, revision).CombinedOutput(); err != nil {
		os.RemoveAll(dir)
		return "", nil, fmt.Errorf("check out deployment revision: %w: %s", err, out)
	}
	cleanup := func() error {
		clean, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		if out, err := exec.CommandContext(clean, "git", "worktree", "remove", "--force", tree).CombinedOutput(); err != nil {
			return fmt.Errorf("remove deployment worktree %s: %w: %s", tree, err, out)
		}
		return os.Remove(dir)
	}
	return filepath.Join(tree, strings.TrimRight(string(prefix), "\r\n")), cleanup, nil
}
