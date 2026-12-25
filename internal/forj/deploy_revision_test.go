package forj

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestDeploymentRevision checks both the commit identity and local edits before Docker access.
func TestDeploymentRevision(t *testing.T) {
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
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.com", "commit", "--allow-empty", "-qm", "test: initialize deployment fixture")
	rev := git("rev-parse", "HEAD")
	listener := DeployListenCmd{Branch: git("symbolic-ref", "--short", "HEAD")}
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
	if err := os.WriteFile(deploymentDir+"/compose.override.yaml", nil, 0600); err != nil {
		t.Fatal(err)
	}
	check(rev, "local changes")
	if err := os.Remove(deploymentDir + "/compose.override.yaml"); err != nil {
		t.Fatal(err)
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
	if err := os.Mkdir("shop", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("shop/openapi.json", []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", "shop/openapi.json")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.com", "commit", "-qm", "test: record generated placeholder")
	rev := git("rev-parse", "HEAD")
	if err := os.Chdir("shop"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := deploymentBuildSource(ctx, strings.Repeat("0", len(rev))); err == nil {
		t.Fatal("accepted a missing revision")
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
	if err := verifyDeploymentRevision(ctx, rev); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := cleanup(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(source); !os.IsNotExist(err) {
		t.Fatal("worktree remains")
	}
}
