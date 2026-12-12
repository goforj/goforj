// Package main provides the Atlas documentation fallback when Git is unavailable.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
)

// main accepts arguments over stdin so private repository addresses stay out of process listings.
func main() {
	var args []string
	if len(os.Args) != 2 || json.NewDecoder(os.Stdin).Decode(&args) != nil || len(args) != 2 {
		fmt.Fprintln(os.Stderr, "expected a Git operation from forj")
		os.Exit(2)
	}
	if err := run(context.Background(), os.Args[1], args[0], args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run limits the helper to operations needed by the documentation cache.
func run(ctx context.Context, operation, path, value string) error {
	client := nativeGitClient{}
	switch operation {
	case "clone":
		return client.Clone(ctx, value, path)
	case "fetch":
		return client.Fetch(ctx, path)
	case "checkout":
		return client.Checkout(ctx, path, value)
	case "pull":
		return client.Pull(ctx, path, value)
	case "revision":
		revision, err := client.Revision(ctx, path)
		if err == nil {
			fmt.Println(revision)
		}
		return err
	default:
		return fmt.Errorf("unknown Git operation %q", operation)
	}
}

type nativeGitClient struct{}

// Clone creates a local checkout for the documentation cache.
func (nativeGitClient) Clone(ctx context.Context, repo string, path string) error {
	_, err := git.PlainCloneContext(ctx, path, false, &git.CloneOptions{URL: repo})
	return err
}

// Fetch refreshes the references available for docs ref selection.
func (nativeGitClient) Fetch(ctx context.Context, path string) error {
	repository, err := git.PlainOpen(path)
	if err != nil {
		return err
	}
	err = repository.FetchContext(ctx, &git.FetchOptions{
		RemoteName: "origin",
		RefSpecs: []config.RefSpec{
			"+refs/heads/*:refs/remotes/origin/*",
			"+refs/tags/*:refs/tags/*",
		},
		Tags:  git.AllTags,
		Force: true,
	})
	if errors.Is(err, git.NoErrAlreadyUpToDate) {
		return nil
	}
	return err
}

// Checkout selects the requested documentation revision in the cache.
func (c nativeGitClient) Checkout(_ context.Context, path string, ref string) error {
	repository, err := git.PlainOpen(path)
	if err != nil {
		return err
	}
	worktree, err := repository.Worktree()
	if err != nil {
		return err
	}
	for _, name := range referenceCandidates(ref) {
		reference, err := repository.Reference(name, true)
		if err != nil {
			continue
		}
		return worktree.Checkout(&git.CheckoutOptions{Hash: reference.Hash()})
	}
	if plumbing.IsHash(ref) {
		return worktree.Checkout(&git.CheckoutOptions{Hash: plumbing.NewHash(ref)})
	}
	return fmt.Errorf("git ref not found: %s", ref)
}

// Pull updates the cached checkout to the requested ref.
func (c nativeGitClient) Pull(ctx context.Context, path string, ref string) error {
	if err := c.Fetch(ctx, path); err != nil {
		return err
	}
	return c.Checkout(ctx, path, ref)
}

// Revision identifies the commit whose documents will be served.
func (nativeGitClient) Revision(_ context.Context, path string) (string, error) {
	repository, err := git.PlainOpen(path)
	if err != nil {
		return "", err
	}
	head, err := repository.Head()
	if err != nil {
		return "", err
	}
	return head.Hash().String(), nil
}

// referenceCandidates supports branch, remote branch, and tag refs without user flags.
func referenceCandidates(ref string) []plumbing.ReferenceName {
	return []plumbing.ReferenceName{
		plumbing.NewBranchReferenceName(ref),
		plumbing.NewRemoteReferenceName("origin", ref),
		plumbing.NewTagReferenceName(ref),
		plumbing.ReferenceName(ref),
	}
}
