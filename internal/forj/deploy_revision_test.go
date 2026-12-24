package forj

import (
	"os"
	"os/exec"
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
	git("commit", "--allow-empty", "-qm", "test: initialize deployment fixture")
	rev := git("rev-parse", "HEAD")
	check(rev, "")
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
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
	git("add", "main.go")
	check(rev, "local changes")
}
