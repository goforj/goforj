package docs

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestGitProviderLoadsDocsFromCache(t *testing.T) {
	source := t.TempDir()
	provider := &GitProvider{
		CacheDir: filepath.Join(t.TempDir(), "cache"),
		Repo:     source,
		Ref:      "main",
		Version:  "test-version",
		Refresh:  true,
	}

	if _, err := provider.Documents(t.Context()); err == nil {
		t.Fatal("expected an error before the source repository exists")
	}
	runTestGit(t, source, "init", "-b", "main")

	docsRoot := filepath.Join(source, "docs")
	if err := os.MkdirAll(docsRoot, 0o755); err != nil {
		t.Fatalf("mkdir docs: %v", err)
	}
	if err := os.WriteFile(filepath.Join(docsRoot, "index.md"), []byte("# Cached Docs\n"), 0o644); err != nil {
		t.Fatalf("write docs: %v", err)
	}
	runTestGit(t, source, "add", ".")
	runTestGit(t, source, "-c", "user.name=Atlas Test", "-c", "user.email=atlas@example.test", "commit", "-m", "Add docs")

	documents, err := provider.Documents(context.Background())
	if err != nil {
		t.Fatalf("documents: %v", err)
	}
	if len(documents) != 1 || documents[0].Title != "Cached Docs" {
		t.Fatalf("unexpected documents %#v", documents)
	}

	wrongRef := &GitProvider{CacheDir: provider.CacheDir, Repo: source, Ref: "unavailable-docs-ref"}
	if _, err := wrongRef.Manifest(t.Context()); err == nil {
		t.Fatal("served cached main docs as an unavailable ref")
	}
	manifest, err := provider.Manifest(context.Background())
	if err != nil {
		t.Fatalf("manifest: %v", err)
	}
	if manifest.Version != "test-version" || manifest.Revision == "" {
		t.Fatalf("unexpected manifest %#v", manifest)
	}
}

func TestGitProviderFallsBackToNativeGit(t *testing.T) {
	source := t.TempDir()
	runTestGit(t, source, "init", "-b", "main")

	docsRoot := filepath.Join(source, "docs")
	if err := os.MkdirAll(docsRoot, 0o755); err != nil {
		t.Fatalf("mkdir docs: %v", err)
	}
	if err := os.WriteFile(filepath.Join(docsRoot, "index.md"), []byte("# Native Docs\n"), 0o644); err != nil {
		t.Fatalf("write docs: %v", err)
	}
	runTestGit(t, source, "add", ".")
	runTestGit(t, source, "-c", "user.name=Atlas Test", "-c", "user.email=atlas@example.test", "commit", "-m", "Add docs")

	provider := &GitProvider{
		CacheDir: filepath.Join(t.TempDir(), "cache"),
		Repo:     source,
		Ref:      "main",
		Version:  "test-version",
		Refresh:  true,
		git: fallbackGitClient{
			shell:  unavailableGitClient{},
			native: nativeGitClient{},
		},
	}

	documents, err := provider.Documents(context.Background())
	if err != nil {
		t.Fatalf("documents: %v", err)
	}
	if len(documents) != 1 || documents[0].Title != "Native Docs" {
		t.Fatalf("unexpected documents %#v", documents)
	}
}

func TestNewGitProviderUsesEnvSelection(t *testing.T) {
	t.Setenv(EnvRepo, "https://example.test/docs.git")
	t.Setenv(EnvRef, "v0.18.0")

	provider := NewGitProvider("test-version")
	if provider.Repo != "https://example.test/docs.git" || provider.Ref != "v0.18.0" {
		t.Fatalf("provider = %#v", provider)
	}
}

type unavailableGitClient struct{}

// Clone simulates a missing Git executable to exercise the native fallback.
func (unavailableGitClient) Clone(context.Context, string, string) error {
	return errGitUnavailable
}

// Fetch simulates a missing Git executable to exercise the native fallback.
func (unavailableGitClient) Fetch(context.Context, string) error {
	return errGitUnavailable
}

// Checkout simulates a missing Git executable to exercise the native fallback.
func (unavailableGitClient) Checkout(context.Context, string, string) error {
	return errGitUnavailable
}

// Pull simulates a missing Git executable to exercise the native fallback.
func (unavailableGitClient) Pull(context.Context, string, string) error {
	return errGitUnavailable
}

// Revision simulates a missing Git executable to exercise the native fallback.
func (unavailableGitClient) Revision(context.Context, string) (string, error) {
	return "", errGitUnavailable
}

// runTestGit builds the local repository used by the docs provider tests.
func runTestGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, output)
	}
}
