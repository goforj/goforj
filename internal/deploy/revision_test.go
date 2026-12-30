package deploy

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestDeploymentRevision checks both the commit identity and local edits before Docker access.
func TestDeploymentRevision(t *testing.T) {
	for _, dir := range []string{".", "production apps/shop"} {
		t.Run(dir, func(t *testing.T) {
			testDeploymentRevision(t, dir)
		})
	}
}

// testDeploymentRevision exercises the same source checks at the repository root and in a nested Project.
func testDeploymentRevision(t *testing.T, dir string) {
	t.Helper()
	t.Chdir(t.TempDir())
	ctx := t.Context()
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.CommandContext(ctx, "git", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	check := func(rev, want string) {
		t.Helper()
		err := verifyDeploymentRevision(ctx, rev)
		if (want == "" && err != nil) || (want != "" && (err == nil || !strings.Contains(err.Error(), want))) {
			t.Fatalf("revision %q: %v, expected %q", rev, err, want)
		}
	}
	check("", "")
	check("main", "full lowercase")
	check(strings.Repeat("a", 40), "read deployment revision")
	git("init", "-q")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.com", "commit", "--allow-empty", "-qm", "test: initialize deployment fixture")
	rev := git("rev-parse", "HEAD")
	listener := ListenCmd{Branch: git("symbolic-ref", "--short", "HEAD")}
	if err := listener.checkBranch(ctx); err != nil {
		t.Fatal(err)
	}
	check(rev, "")
	if err := prepareDeploymentDir(deploymentDir); err != nil {
		t.Fatal(err)
	}
	// The host lock rechecks HEAD before any Compose descriptors are published.
	for _, subdir := range []string{"image-" + strings.Repeat("a", 64), ".build-123"} {
		dir := filepath.Join(deploymentDir, subdir)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "app"), []byte("fixture"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	check(rev, "")
	if err := os.WriteFile(deploymentDir+"/compose.yaml", nil, 0600); err != nil {
		t.Fatal(err)
	}
	check(rev, "")
	for _, file := range []string{"deploy.yaml", "deploy/production.yml", deploymentDir + "/.env.example", deploymentDir + "/compose.override.yaml", "other/deploy/production/.gitignore"} {
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, nil, 0600); err != nil {
			t.Fatal(err)
		}
		check(rev, "local changes")
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
	}
	git("add", deploymentDir+"/compose.yaml")
	check(rev, "local changes")
	git("rm", "--cached", deploymentDir+"/compose.yaml")
	check(strings.Repeat("0", len(rev)), "expected")
	if err := os.WriteFile("main.go", []byte("package main"), 0600); err != nil {
		t.Fatal(err)
	}
	check(rev, "local changes")
	if err := listener.checkBranch(ctx); err == nil || !strings.Contains(err.Error(), "git status") {
		t.Fatalf("dirty listener checkout: %v", err)
	}
	git("add", "main.go")
	check(rev, "local changes")
}

// TestDeploymentCheckoutInspection rejects incomplete Git results before interpreting any local paths.
func TestDeploymentCheckoutInspection(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Git fixture")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if err := checkDeploymentChanges(t.Context()); err == nil || !strings.Contains(err.Error(), "check deployment checkout") {
		t.Fatalf("missing git: %v", err)
	}
	const git = `#!/bin/sh
case "$*" in
  *"status --porcelain"*) printf '?? deploy/production.yml\000' ;;
  *) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(git), 0700); err != nil {
		t.Fatal(err)
	}
	if err := checkDeploymentChanges(t.Context()); err == nil || !strings.Contains(err.Error(), "locate deployment project") {
		t.Fatalf("unavailable Project prefix: %v", err)
	}
}

// TestDeploymentBuildDirectory preserves operator rules and reports an unusable deployment path before building.
func TestDeploymentBuildDirectory(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("blocked", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := prepareDeploymentDir("blocked"); err == nil {
		t.Fatal("accepted a regular file as the deployment directory")
	}
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	const rules = "operator-rules\n"
	path := filepath.Join(deploymentDir, ".gitignore")
	if err := os.WriteFile(path, []byte(rules), 0600); err != nil {
		t.Fatal(err)
	}
	if err := prepareDeploymentDir(deploymentDir); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != rules {
		t.Fatalf("operator ignore file changed: %v", err)
	}
}

// TestDeploymentBuildSource checks isolation for a nested Project even when the build is cancelled.
func TestDeploymentBuildSource(t *testing.T) {
	t.Chdir(t.TempDir())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if _, _, err := deploymentBuildSource(ctx, "missing"); err == nil {
		t.Fatal("accepted a non-repository")
	}
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.CommandContext(ctx, "git", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	const nested = "production apps/shop"
	if err := os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nested+"/openapi.json", []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", nested+"/openapi.json")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.com", "commit", "-qm", "test: record generated placeholder")
	rev := git("rev-parse", "HEAD")
	if err := os.Chdir(nested); err != nil {
		t.Fatal(err)
	}
	if _, _, err := deploymentBuildSource(ctx, strings.Repeat("0", len(rev))); err == nil {
		t.Fatal("accepted a missing revision")
	}
	worktrees := git("worktree", "list", "--porcelain")
	stack := newDeploymentStack("shop")
	plan := deploymentPlan{deploymentStack: &stack}
	if err := plan.build(ctx, "amd64", rev); err != nil {
		t.Fatalf("an isolated build must not require local runtime secrets: %v", err)
	}
	if git("worktree", "list", "--porcelain") != worktrees {
		t.Fatal("release packaging left a build checkout behind")
	}
	source, cleanup, err := deploymentBuildSource(ctx, rev)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(source, "openapi.json")
	if data, err := os.ReadFile(path); err != nil || string(data) != "original" {
		t.Fatal(string(data), err)
	}
	if err := os.WriteFile(path, []byte("generated"), 0600); err != nil {
		t.Fatal(err)
	}
	index := git("rev-parse", "--git-path", "index")
	before, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes("openapi.json", past, past); err != nil {
		t.Fatal(err)
	}
	if err := verifyDeploymentRevision(ctx, rev); err != nil {
		t.Fatal(err)
	}
	if after, err := os.ReadFile(index); err != nil || !bytes.Equal(before, after) {
		t.Fatalf("checking a clean revision refreshed the Git index: %v", err)
	}
	cancel()
	if err := cleanup(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(source); !os.IsNotExist(err) {
		t.Fatal("worktree remains")
	}
}
