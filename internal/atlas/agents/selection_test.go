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
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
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
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if !Gemini.DetectSystem(ctx) {
		t.Fatal("Gemini home directory not detected")
	}
}

// TestDiscoveryPaths verifies native defaults and rejects ambiguous configuration roots.
func TestDiscoveryPaths(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, tc := range []struct {
		agent     Agent
		env, path string
	}{
		{Codex, "CODEX_HOME", ".codex/AGENTS.md"},
		{OpenCode, "XDG_CONFIG_HOME", ".config/opencode/AGENTS.md"},
		{Claude, "CLAUDE_CONFIG_DIR", ".claude/CLAUDE.md"},
		{Gemini, "GEMINI_CLI_HOME", ".gemini/GEMINI.md"},
		{Copilot, "COPILOT_HOME", ".copilot/instructions/goforj-atlas.instructions.md"},
	} {
		t.Setenv(tc.env, "")
		if path, err := tc.agent.DiscoveryPath(); err != nil || path != filepath.Join(home, tc.path) {
			t.Fatalf("%s: %s, %v", tc.agent, path, err)
		}
		t.Setenv(tc.env, "relative")
		if _, err := tc.agent.DiscoveryPath(); err == nil {
			t.Fatalf("accepted relative %s", tc.env)
		}
	}
	if _, err := Agent("unknown").DiscoveryPath(); err == nil {
		t.Fatal("accepted unknown client")
	}
}

// TestOpenCodeDetection distinguishes a shared AGENTS.md from OpenCode configuration.
func TestOpenCodeDetection(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if OpenCode.DetectProject(root) || !Codex.DetectProject(root) {
		t.Fatal("ambiguous shared instructions")
	}
	if err := os.WriteFile(filepath.Join(root, "opencode.jsonc"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if !OpenCode.DetectProject(root) || Codex.DetectProject(root) {
		t.Fatal("OpenCode project not recognized")
	}
	if err := os.Mkdir(filepath.Join(root, "opencode"), 0700); err != nil {
		t.Fatal(err)
	}
	if !OpenCode.DetectSystem(t.Context()) {
		t.Fatal("missing OpenCode detection")
	}
}

// TestOpenCodeLauncherShape prevents disabled and remote definitions from passing the local probe.
func TestOpenCodeLauncherShape(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct {
		entry   string
		invalid bool
	}{
		{`{"type":"local","command":["forj","atlas:mcp"],"enabled":false}`, false},
		{`{"type":"remote","command":["forj","atlas:mcp"]}`, false},
		{`{"type":"local","command":"forj atlas:mcp"}`, true},
	} {
		if err := os.WriteFile(OpenCode.MCPConfigPath(root), []byte(`{"mcp":{"goforj-atlas":`+tc.entry+`}}`), 0600); err != nil {
			t.Fatal(err)
		}
		if ok, err := ProjectMCPConfigured(OpenCode, root); ok || (err != nil) != tc.invalid {
			t.Fatalf("%s: configured=%t err=%v", tc.entry, ok, err)
		}
	}
}
