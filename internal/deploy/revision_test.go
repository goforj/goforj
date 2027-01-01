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

// revisionGit keeps Git assertions usable after a simulated deployment cancellation.
func revisionGit(t *testing.T) func(...string) string {
	t.Helper()
	return func(args ...string) string {
		t.Helper()
		out, err := exec.CommandContext(t.Context(), "git", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
}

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
	git := revisionGit(t)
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
  "rev-parse --show-prefix") test -n "$FORJ_TEST_PREVIEW" ;;
  *) exit 1 ;;
esac
`
	t.Setenv("FORJ_TEST_PREVIEW", "")
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(git), 0700); err != nil {
		t.Fatal(err)
	}
	if err := checkDeploymentChanges(t.Context()); err == nil || !strings.Contains(err.Error(), "locate deployment project") {
		t.Fatalf("unavailable Project prefix: %v", err)
	}
	t.Setenv("FORJ_TEST_PREVIEW", "1")
	t.Setenv("TMPDIR", t.TempDir())
	if _, err := (Cmd{Revision: "fixture"}).previewPlan(t.Context()); err == nil || !strings.Contains(err.Error(), "read deployment revision for preview") {
		t.Fatalf("failed Git export silently used local files: %v", err)
	}
	if entries, err := os.ReadDir(os.TempDir()); err != nil || len(entries) != 0 {
		t.Fatalf("failed preview left a temporary checkout: %v, %v", entries, err)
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
	if _, _, err := (Cmd{Revision: "missing"}).buildSource(ctx); err == nil {
		t.Fatal("accepted a non-repository")
	}
	git := revisionGit(t)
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
	if _, _, err := (Cmd{Revision: strings.Repeat("0", len(rev))}).buildSource(ctx); err == nil {
		t.Fatal("accepted a missing revision")
	}
	worktrees := git("worktree", "list", "--porcelain")
	preview, remove, err := (Cmd{Revision: rev, DryRun: true}).buildSource(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(preview, "openapi.json")); err != nil || string(data) != "original" {
		t.Fatalf("preview lost a nested Project: %q, %v", data, err)
	}
	if git("worktree", "list", "--porcelain") != worktrees {
		t.Fatal("a preview registered a worktree")
	}
	if err := remove(); err != nil {
		t.Fatal(err)
	}
	source, cleanup, err := (Cmd{Revision: rev}).buildSource(ctx)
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
	if git("worktree", "list", "--porcelain") != worktrees {
		t.Fatal("release packaging left a build checkout behind")
	}
}

// TestRevisionDatabaseDrivers checks both directions of a disagreement between
// the developer's ignored .env and the clean checkout used by the compiler.
func TestRevisionDatabaseDrivers(t *testing.T) {
	for _, tc := range []struct {
		tracked, local string
		allowed        bool
	}{
		{"sqlite", "sqlite,postgres", false},
		{"sqlite,postgres", "sqlite", true},
	} {
		t.Run(tc.tracked, func(t *testing.T) {
			path := writeDatabaseSelectionFixture(t, "sqlite", tc.local, "DB_DRIVER=postgres\n")
			for file, body := range map[string]string{
				".gitignore":   ".env\nproduction.env\n",
				".env.example": "DB_DRIVER=sqlite\nDB_SUPPORTED_DRIVERS=" + tc.tracked + "\n",
			} {
				if err := os.WriteFile(file, []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			git := revisionGit(t)
			git("init", "-q")
			git("add", ".goforj.yml", ".gitignore", ".env.example")
			git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.com", "commit", "-qm", "test: capture database inputs")
			revision := git("rev-parse", "HEAD")
			before := git("worktree", "list", "--porcelain")
			for _, preview := range []bool{false, true} {
				cmd := Cmd{Revision: revision, DryRun: preview, EnvFile: path}
				var err error
				if preview {
					_, _, err = captureUseOutput(t, func() error { return cmd.Run(t.Context()) })
				} else {
					source, cleanup, sourceErr := cmd.buildSource(t.Context())
					if sourceErr != nil {
						t.Fatal(sourceErr)
					}
					_, err = planTargetInputs(source, "production", &releaseWork{dir: "release"}, path)
					if cleanupErr := cleanup(); cleanupErr != nil {
						t.Fatal(cleanupErr)
					}
				}
				if (err == nil) != tc.allowed || err != nil && !strings.Contains(err.Error(), "not compiled") {
					t.Fatalf("preview=%v allowed=%v: %v", preview, tc.allowed, err)
				}
			}
			if git("worktree", "list", "--porcelain") != before || git("status", "--porcelain") != "" {
				t.Fatal("planning a revision changed the developer's checkout")
			}
		})
	}
}

// TestRevisionSubmodules protects offline preview and release builds from
// silently losing pinned dependencies in a nested Project.
func TestRevisionSubmodules(t *testing.T) {
	for _, link := range []string{"apps/shop/support library", "libraries/shared"} {
		t.Run(link, func(t *testing.T) {
			testRevisionSubmodule(t, link)
		})
	}
}

// testRevisionSubmodule treats a local replacement in a sibling directory
// exactly like an in-Project dependency, including its nested Git links.
func testRevisionSubmodule(t *testing.T, link string) {
	t.Helper()
	t.Chdir(t.TempDir())
	git := revisionGit(t)
	const projectDir = "apps/shop"
	dependency, err := filepath.Rel(projectDir, link)
	if err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(dependency, "codec")
	writeOverrideInput(t, projectDir, "go.mod", "module example.com/shop\n\ngo 1.27.0\nrequire example.com/shared v0.0.0\nreplace example.com/shared => \"./"+filepath.ToSlash(dependency)+"\"\n")
	writeOverrideInput(t, projectDir, "shop.go", "package shop\nimport _ \"example.com/shared/codec\"\n")
	writeOverrideInput(t, link, "go.mod", "module example.com/shared\n\ngo 1.27.0\n")
	initRepo := func(dir, link string) {
		t.Helper()
		git("init", "-q", dir)
		if link != "" {
			writeOverrideInput(t, dir, ".gitmodules", "[submodule \"dependency\"]\npath = "+link+"\nurl = ../dependency\n")
		}
		git("-C", dir, "add", ".")
		git("-C", dir, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.com", "commit", "-qm", "test: pin dependency")
	}
	leaf := filepath.Join(projectDir, child)
	writeOverrideInput(t, leaf, "codec.go", "package codec\n")
	writeOverrideInput(t, leaf, ".gitignore", ".env\n")
	initRepo(leaf, "")
	initRepo(filepath.Join(projectDir, dependency), "codec")
	initRepo(".", link)
	t.Chdir(projectDir)
	writeOverrideInput(t, child, ".env", "local only")
	writeOverrideInput(t, "../other", "scratch.txt", "unrelated local change")
	revision := git("rev-parse", "HEAD")
	if err := verifyDeploymentRevision(t.Context(), revision); err != nil {
		t.Fatal(err)
	}
	trees := git("worktree", "list", "--porcelain")
	for _, preview := range []bool{true, false} {
		c := Cmd{Revision: revision, DryRun: preview}
		dir, cleanup, err := c.buildSource(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if body, err := os.ReadFile(filepath.Join(dir, child, "codec.go")); err != nil || string(body) != "package codec\n" {
			t.Errorf("missing pinned dependency: %s, %v", body, err)
		}
		cmd := exec.CommandContext(t.Context(), "go", "build", "-mod=readonly", "-buildvcs=false", ".")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("build staged dependency (preview=%t): %v: %s", preview, err, output)
		}
		for _, file := range []string{filepath.Join(child, ".env"), filepath.Join(child, ".git"), "../other/scratch.txt"} {
			if _, err := os.Lstat(filepath.Join(dir, file)); !os.IsNotExist(err) {
				t.Errorf("copied private checkout file %s: %v", file, err)
			}
		}
		if err := cleanup(); err != nil {
			t.Fatal(err)
		}
	}
	git("config", "submodule.dependency.ignore", "all")
	writeOverrideInput(t, child, "codec.go", "package changed\n")
	if err := verifyDeploymentRevision(t.Context(), revision); err == nil || !strings.Contains(err.Error(), "local changes") {
		t.Fatalf("accepted modified submodule: %v", err)
	}
	if err := os.Rename(child, filepath.Join(t.TempDir(), "uninitialized")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	for _, preview := range []bool{true, false} {
		if _, _, err := (Cmd{Revision: revision, DryRun: preview}).buildSource(t.Context()); err == nil || !strings.Contains(err.Error(), "git submodule update --init --recursive") {
			t.Fatalf("missing dependency lost recovery instructions: %v", err)
		}
	}
	if git("worktree", "list", "--porcelain") != trees {
		t.Fatal("temporary build checkout still registered")
	}
}
