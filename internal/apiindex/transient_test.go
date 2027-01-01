package apiindex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"goforj.dev/web/webindex"
)

// TestTransientBuildPreservesCheckout compiles the real generated embed through an overlay without changing source or published artifacts.
func TestTransientBuildPreservesCheckout(t *testing.T) {
	for _, state := range []string{"clean", "edited", "absent", "failed build"} {
		t.Run(state, func(t *testing.T) {
			fixture := writeStagedFixture(t)
			document := writeTestOpenAPIEmbed(t, fixture.root)
			original := []byte("{\"source\":\"committed\"}\n")
			if err := os.WriteFile(document, original, 0600); err != nil {
				t.Fatal(err)
			}
			// A tiny HTTP holder lets the generated declaration compile without importing the runtime.
			for name, body := range map[string]string{
				"internal/http/embed.go": "package http\nvar EmbeddedOpenAPI []byte\n",
				"cmd/app/main.go":        "package main\nimport \"os\"\nfunc main() { os.Stdout.Write(openAPI) }\n",
			} {
				path := filepath.Join(fixture.root, name)
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			// Start without public build output, as in a clean generated clone.
			if err := os.RemoveAll(filepath.Join(fixture.root, "build")); err != nil {
				t.Fatal(err)
			}
			git := func(args ...string) []byte {
				t.Helper()
				cmd := exec.Command("git", args...)
				cmd.Dir = fixture.root
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("git %v: %s: %v", args, out, err)
				}
				return out
			}
			git("init", "-q")
			git("add", ".")
			git("-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "fixture")
			if state == "edited" {
				original = []byte("local uncommitted document\n")
				if err := os.WriteFile(document, original, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if state == "absent" {
				if err := os.Remove(document); err != nil {
					t.Fatal(err)
				}
			}
			before := git("status", "--porcelain", "--untracked-files=all")
			prepared, err := newTestRunner().Prepare(Options{Root: fixture.root, Transient: true})
			if err != nil {
				t.Fatal(err)
			}
			candidate := prepared.Candidate.(*preparedCandidate)
			defer candidate.Discard()
			if got := git("status", "--porcelain", "--untracked-files=all"); !bytes.Equal(before, got) {
				t.Fatalf("prepare changed checkout: before %q, after %q", before, got)
			}
			binary := filepath.Join(t.TempDir(), "app.exe")
			args := []string{"build", "-overlay", prepared.CompilerOverlay, "-o", binary, "./cmd/app"}
			if state == "failed build" {
				args = append(args, "./missing")
			}
			cmd := exec.Command("go", args...)
			cmd.Dir = fixture.root
			output, buildErr := cmd.CombinedOutput()
			if state == "failed build" {
				if buildErr == nil {
					t.Fatal("invalid build succeeded")
				}
			} else {
				if buildErr != nil {
					t.Fatalf("compile overlay: %s: %v", output, buildErr)
				}
				embedded, err := exec.Command(binary).Output()
				if err != nil || !json.Valid(embedded) || !bytes.Equal(embedded, candidate.candidates.openAPI.content) {
					t.Fatalf("embedded document differs: %s: %v", embedded, err)
				}
				if err := candidate.Publish(); err != nil {
					t.Fatal(err)
				}
			}
			stage := candidate.stagingDir
			if err := candidate.Discard(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(stage); !os.IsNotExist(err) {
				t.Fatalf("private outputs remain: %v", err)
			}
			if got := git("status", "--porcelain", "--untracked-files=all"); !bytes.Equal(before, got) {
				t.Fatalf("build changed checkout: before %q, after %q", before, got)
			}
			if state != "absent" {
				body, err := os.ReadFile(document)
				if err != nil || !bytes.Equal(body, original) {
					t.Fatalf("source document changed: %q: %v", body, err)
				}
			}
		})
	}
}

// TestTransientCLIOnlyPreservesArtifacts prevents a deployment build from cleaning local indexing output.
func TestTransientCLIOnlyPreservesArtifacts(t *testing.T) {
	fixture := writeStagedFixture(t)
	if err := os.WriteFile(filepath.Join(fixture.root, ".goforj.yml"), []byte("render:\n  components:\n    cli: true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	preparation, err := newTestRunner().Prepare(Options{Root: fixture.root, Transient: true})
	if err != nil || preparation.Candidate != nil {
		t.Fatalf("CLI-only preparation: %+v, %v", preparation, err)
	}
	assertArtifactContents(t, fixture.paths, fixture.previous)
}

// TestTransientPreservesPublishedArtifacts keeps existing local contracts and edits made while compilation is pending.
func TestTransientPreservesPublishedArtifacts(t *testing.T) {
	fixture := writeStagedFixture(t)
	document := writeTestOpenAPIEmbed(t, fixture.root)
	preparation, err := newTestRunner().Prepare(Options{Root: fixture.root, Transient: true})
	if err != nil {
		t.Fatal(err)
	}
	defer preparation.Candidate.Discard()
	if err := os.WriteFile(document, []byte("edit during compilation\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := preparation.Candidate.Publish(); err != nil {
		t.Fatal(err)
	}
	if err := preparation.Candidate.Discard(); err != nil {
		t.Fatal(err)
	}
	assertArtifactContents(t, fixture.paths, fixture.previous)
	body, err := os.ReadFile(document)
	if err != nil || string(body) != "edit during compilation\n" {
		t.Fatalf("concurrent source edit lost: %q: %v", body, err)
	}
}

// TestTransientIndexFailureDiscardsPrivateOutputs verifies an indexing error cannot leave staging output in either workspace.
func TestTransientIndexFailureDiscardsPrivateOutputs(t *testing.T) {
	fixture := writeStagedFixture(t)
	runner := newTestRunner()
	failure := errors.New("index failed")
	var stage string
	runner.runCached = func(_ context.Context, options webindex.IndexOptions, _ webindex.BuildCache) (webindex.BuildResult, error) {
		stage = filepath.Dir(options.OutPath)
		return webindex.BuildResult{}, failure
	}
	_, err := runner.Prepare(Options{Root: fixture.root, Transient: true})
	if !errors.Is(err, failure) {
		t.Fatalf("index error lost: %v", err)
	}
	if stage == "" {
		t.Fatal("index did not run")
	}
	if _, err := os.Stat(stage); !os.IsNotExist(err) {
		t.Fatalf("failed index left outputs: %v", err)
	}
	assertArtifactContents(t, fixture.paths, fixture.previous)
}
