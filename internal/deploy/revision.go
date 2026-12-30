package deploy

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
	// A preview must not refresh the checkout's on-disk Git index.
	changes, err := exec.CommandContext(ctx, "git", "--no-optional-locks", "status", "--porcelain", "-z", "--untracked-files=all", "--", ".").Output()
	if err != nil {
		return fmt.Errorf("check deployment checkout: %w", err)
	}
	if len(changes) == 0 {
		return nil
	}
	prefix, err := deploymentGitPrefix(ctx)
	if err != nil {
		return err
	}
	for change := range strings.SplitSeq(strings.TrimSuffix(string(changes), "\x00"), "\x00") {
		// Git porcelain paths start at the repository root, even with a Project pathspec.
		path, untracked := strings.CutPrefix(change, "?? "+prefix)
		if untracked {
			switch path {
			case "deploy/production/.gitignore", "deploy/production/.env",
				"deploy/production/compose.yaml", "deploy/production/forj.deploy.yml",
				"_data/forj/production.lock":
				continue
			}
		}
		return errors.New("deployment source has local changes, use a clean checkout of the tested revision")
	}
	return nil
}

// deploymentGitPrefix keeps the checkout check and detached build rooted in the same Project.
func deploymentGitPrefix(ctx context.Context) (string, error) {
	prefix, err := exec.CommandContext(ctx, "git", "rev-parse", "--show-prefix").Output()
	if err != nil {
		return "", fmt.Errorf("locate deployment project: %w", err)
	}
	return strings.TrimRight(string(prefix), "\r\n"), nil
}

// buildSource keeps planning and compilation on the same revision. In particular,
// a developer's ignored .env must not select drivers for a clean CI build.
func (c Cmd) buildSource(ctx context.Context) (string, func() error, error) {
	if c.Revision == "" {
		return ".", func() error { return nil }, nil
	}
	prefix, err := deploymentGitPrefix(ctx)
	if err != nil {
		return "", nil, err
	}
	dir, err := os.MkdirTemp("", "forj-release-")
	if err != nil {
		return "", nil, err
	}
	tree := filepath.Join(dir, "source")
	if c.DryRun {
		// The verified index matches HEAD. Export it privately without registering
		// a worktree, running checkout hooks or refreshing the user's Git index.
		cleanup := func() error { return os.RemoveAll(dir) }
		dest := "--prefix=" + filepath.ToSlash(tree) + "/"
		if err := exec.CommandContext(ctx, "git", "--no-optional-locks", "checkout-index", "--all", dest).Run(); err != nil {
			return "", nil, errors.Join(fmt.Errorf("read deployment revision for preview: %w", err), cleanup())
		}
		return filepath.Join(tree, prefix), cleanup, nil
	}
	if out, err := exec.CommandContext(ctx, "git", "worktree", "add", "--quiet", "--detach", tree, c.Revision).CombinedOutput(); err != nil {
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
	return filepath.Join(tree, prefix), cleanup, nil
}
