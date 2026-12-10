package testkit

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"golang.org/x/mod/modfile"
)

const frameworkModule = "goforj.dev"

// RepoRoot centralizes repo root behavior so callers follow the same contract.
func RepoRoot() (string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("resolve working directory: %w", err)
	}
	if root, ok := findRepoRoot(wd); ok {
		return root, nil
	}
	if _, file, _, ok := runtime.Caller(0); ok {
		if root, found := findRepoRoot(filepath.Dir(file)); found {
			return root, nil
		}
	}
	return "", fmt.Errorf("resolve repo root from %q", wd)
}

// findRepoRoot centralizes find repo root behavior so callers follow the same contract.
func findRepoRoot(start string) (string, bool) {
	dir := start
	for {
		if isRepoRoot(dir) {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", false
}

// isRepoRoot distinguishes the framework sources from consumer modules with a similarly named CLI.
func isRepoRoot(dir string) bool {
	if info, err := os.Stat(filepath.Join(dir, "cmd", "forj")); err != nil || !info.IsDir() {
		return false
	}
	data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	return err == nil && modfile.ModulePath(data) == frameworkModule
}

// UseFrameworkCheckout makes a generated test module exercise the same framework sources as its generator.
func UseFrameworkCheckout(t *testing.T, dir string) {
	t.Helper()
	root, err := RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "mod", "edit", "-replace="+frameworkModule+"="+root)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("select framework checkout: %v\n%s", err, out)
	}
}
