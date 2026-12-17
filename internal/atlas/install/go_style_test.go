package install

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"goforj.dev/internal/atlas/agents"
	"goforj.dev/internal/atlas/config"
	"goforj.dev/project"
)

// TestGoStyleReference checks that every native client can reach one shared offline copy.
func TestGoStyleReference(t *testing.T) {
	root := writeGuidanceTestProject(t)
	opts := Options{Root: root, AllAgents: true, Guidelines: boolValue(true), DryRun: true}
	installer := NewInstaller()
	preview, err := installer.Install(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, ".goforj", "go-style")
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("dry run created %s", dir)
	}
	opts.DryRun = false
	result, err := installer.Install(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 3 {
		t.Fatalf("unexpected reference files %v, %v", entries, err)
	}
	for name, token := range map[string]string{"guide.md": "# Go Style Guide", "decisions.md": `id="indentation-confusion"`, "best-practices.md": "### Designing effective interfaces"} {
		path := filepath.Join(dir, name)
		if !slices.Contains(preview.Files, path) || !slices.Contains(result.Files, path) {
			t.Errorf("missing planned or installed file %s", path)
		}
		body := readGuidanceTestFile(t, path)
		for _, want := range []string{token, "CC BY 3.0", "**Good**", "(guide.md)", "(decisions.md)", "(best-practices.md)"} {
			if !strings.Contains(body, want) || strings.Contains(body, "index.md") {
				t.Errorf("check %q and offline links in %s", want, name)
			}
		}
		for _, agent := range agents.Builtins() {
			native := agent.GuidelinesPath(root)
			rel, err := filepath.Rel(filepath.Dir(native), path)
			if err != nil {
				t.Fatal(err)
			}
			instructions := readGuidanceTestFile(t, native)
			for _, want := range []string{"(" + filepath.ToSlash(rel) + ")", "constant, package-level variable, function and method, including unexported ones", "Start each doc comment with the declared name"} {
				if !strings.Contains(instructions, want) {
					t.Errorf("%s missing %s", native, want)
				}
			}
		}
	}
}

// TestGoStyleLifecycle covers skills-only installs, stale copies and preservation of local edits.
func TestGoStyleLifecycle(t *testing.T) {
	root := writeGuidanceTestProject(t)
	if err := config.Save(root, config.Config{Version: config.CurrentVersion, Features: config.Features{Skills: true}, Agents: []string{"codex"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := ReconcileAgentGuidance(root, project.AgentGuidanceNone); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, ".goforj", "go-style", "guide.md")
	original := readGuidanceTestFile(t, path)
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write(strings.ReplaceAll(original, "\n", "\r\n"))
	if plan, err := planGoStyle(root, true); err != nil || len(plan) != 0 {
		t.Fatalf("unexpected rewrite of CRLF copy: %d, %v", len(plan), err)
	}
	write(styleHeader([]byte("old")) + "\nold")
	status, err := Status(t.Context(), StatusOptions{Root: root})
	if err != nil || !strings.Contains(strings.Join(status.Warnings, " "), "Google Go Style reference is missing or stale") {
		t.Fatalf("doctor missed stale reference: %v, %v", status.Warnings, err)
	}
	if _, err := ReconcileAgentGuidance(root, project.AgentGuidanceNone); err != nil || readGuidanceTestFile(t, path) != original {
		t.Fatalf("failed to refresh reference: %v", err)
	}
	write(original + "local notes")
	if _, err := ReconcileAgentGuidance(root, project.AgentGuidanceBaseline); err == nil || !strings.Contains(err.Error(), "preserving custom file") {
		t.Fatalf("expected conflict, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatal("conflict published partial guidance")
	}
	plan, err := planGoStyle(root, false)
	if err != nil || len(plan) != 2 {
		t.Fatalf("expected two managed removals, got %d, %v", len(plan), err)
	}
	if _, err := plan.apply(false); err != nil || readGuidanceTestFile(t, path) != original+"local notes" {
		t.Fatalf("failed to preserve edits: %v", err)
	}
}

// TestGoStyleRejectsSymlinks keeps installed reference files inside the Project.
func TestGoStyleRejectsSymlinks(t *testing.T) {
	for _, relative := range []string{".goforj", ".goforj/go-style", ".goforj/go-style/guide.md"} {
		root := t.TempDir()
		path := filepath.Join(root, relative)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(t.TempDir(), path); err != nil {
			t.Fatal(err)
		}
		if _, err := planGoStyle(root, true); err == nil {
			t.Errorf("accepted symlink %s", path)
		}
	}
}
