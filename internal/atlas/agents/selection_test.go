package agents

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestRecommendedAgentsSelectsOnePreferredInstalledAgent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, dir := range []string{".codex", ".claude", ".gemini"} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	recommended := RecommendedAgents(AgentOptions(context.Background()))
	if len(recommended) != 1 || recommended[0] != "codex" {
		t.Fatalf("recommended agents = %v, want [codex]", recommended)
	}
}

func TestAgentOptionsIgnoresParentProjectAgentFiles(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "CLAUDE.md"), []byte("# Parent project rules\n"), 0o644); err != nil {
		t.Fatalf("write parent project fixture: %v", err)
	}
	t.Chdir(root)
	for _, option := range AgentOptions(context.Background()) {
		if option.Name == "claude" && option.Detected {
			t.Fatal("new-project selection inherited Claude from the parent project")
		}
	}
}

// TestAgentDetectionUsesNativeInstallSignals covers the clients whose executables and extension paths differ.
func TestAgentDetectionUsesNativeInstallSignals(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("PATH", t.TempDir())
	ctx := t.Context()
	for _, agent := range Builtins() {
		if agent.DetectSystem(ctx) || agent.DetectProject(home) {
			t.Fatalf("%s detected in an empty environment", agent)
		}
	}
	for _, path := range []string{".codex", ".claude", ".vscode-insiders/extensions/GitHub.Copilot-1"} {
		if err := os.MkdirAll(filepath.Join(home, path), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, agent := range []Agent{Codex, Claude, Copilot} {
		if !agent.DetectSystem(ctx) {
			t.Errorf("%s installation not detected", agent)
		}
	}
	executable := "gemini"
	if runtime.GOOS == "windows" {
		executable += ".exe"
	}
	if err := os.WriteFile(filepath.Join(os.Getenv("PATH"), executable), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if !Gemini.DetectSystem(ctx) {
		t.Fatal("Gemini executable not detected")
	}
	if err := os.MkdirAll(filepath.Join(home, ".gemini"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	if !Gemini.DetectSystem(ctx) {
		t.Fatal("Gemini home directory not detected")
	}
}
