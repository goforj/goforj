package deploy

import (
	"bytes"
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

// checkDeploymentChanges covers the entire revision, including sibling modules
// used by a nested Project. Only this Project can contribute release metadata.
func checkDeploymentChanges(ctx context.Context) error {
	// A preview must not refresh the checkout's on-disk Git index.
	changes, err := exec.CommandContext(ctx, "git", "--no-optional-locks", "status", "--porcelain", "-z", "--untracked-files=all", "--ignore-submodules=none").Output()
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
		if file, untracked := strings.CutPrefix(change, "?? "); untracked {
			// Untracked files outside this Project never enter the exported index.
			path, inProject := strings.CutPrefix(file, prefix)
			if !inProject {
				continue
			}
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
	// Both Git and go.mod replacements can cross the Project directory.
	// Export the verified repository once, then build from its Project.
	root, err := filepath.Rel(filepath.FromSlash(prefix), ".")
	if err != nil {
		return "", nil, err
	}
	tree, cleanup, err := c.revisionCheckout(ctx, root)
	if err != nil {
		return "", nil, err
	}
	if err := exportSubmodules(ctx, root, tree); err != nil {
		return "", nil, errors.Join(err, cleanup())
	}
	return filepath.Join(tree, prefix), cleanup, nil
}

// revisionCheckout keeps Git metadata available to real builds while leaving
// the checkout and worktree registry untouched during offline previews.
func (c Cmd) revisionCheckout(ctx context.Context, root string) (string, func() error, error) {
	dir, err := os.MkdirTemp("", "forj-release-")
	if err != nil {
		return "", nil, err
	}
	tree := filepath.Join(dir, "source")
	if c.DryRun {
		// The verified index matches HEAD. Export it privately without registering
		// a worktree, running checkout hooks or refreshing the user's Git index.
		cleanup := func() error { return os.RemoveAll(dir) }
		if err := exportRevisionIndex(ctx, root, tree); err != nil {
			return "", nil, errors.Join(fmt.Errorf("read deployment revision for preview: %w", err), cleanup())
		}
		return tree, cleanup, nil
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
	return tree, cleanup, nil
}

// exportRevisionIndex leaves ignored local files and Git metadata out of the build.
func exportRevisionIndex(ctx context.Context, source, dest string) error {
	prefix := "--prefix=" + filepath.ToSlash(dest) + "/"
	cmd := exec.CommandContext(ctx, "git", "--no-optional-locks", "checkout-index", "--all", prefix)
	cmd.Dir = source
	return cmd.Run()
}

// exportSubmodules fills the empty Git link directories left by checkout-index
// and worktree add. Use only initialized checkouts at the recorded commit, so
// a preview never fetches dependencies or consumes ignored developer files.
func exportSubmodules(ctx context.Context, source, dest string) error {
	cmd := exec.CommandContext(ctx, "git", "--no-optional-locks", "ls-files", "--stage", "-z", "--", ".")
	cmd.Dir = source
	entries, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("list deployment submodules: %w", err)
	}
	for entry := range bytes.SplitSeq(entries, []byte{0}) {
		link, ok := bytes.CutPrefix(entry, []byte("160000 "))
		if !ok {
			continue
		}
		revision, name, ok := strings.Cut(string(link), " 0\t")
		if !ok || !deploymentCommit.MatchString(revision) || !filepath.IsLocal(name) {
			return errors.New("invalid Git submodule entry in deployment checkout")
		}
		module := filepath.Join(source, name)
		// Explicit .git prevents an empty submodule from resolving its parent repository.
		head, err := exec.CommandContext(ctx, "git", "-C", module, "--git-dir=.git", "rev-parse", "--verify", "HEAD").Output()
		if err != nil || strings.TrimSpace(string(head)) != revision {
			return fmt.Errorf("submodule %q needs commit %s. Run git submodule update --init --recursive before deploying", module, revision)
		}
		target := filepath.Join(dest, name)
		if err := exportRevisionIndex(ctx, module, target); err != nil {
			return fmt.Errorf("export deployment submodule %q: %w", module, err)
		}
		if err := exportSubmodules(ctx, module, target); err != nil {
			return err
		}
	}
	return nil
}
