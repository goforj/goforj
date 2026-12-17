package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGeminiWriteMCPConfigPreservesExistingSettings(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, ".gemini", "settings.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir settings dir: %v", err)
	}
	if err := os.WriteFile(path, []byte(`{"ui":{"theme":"GitHub"}}`), 0o644); err != nil {
		t.Fatalf("write settings: %v", err)
	}

	err := applyTestMCPConfig(Gemini, root, true, MCPServerConfig{
		Name:    "goforj-atlas",
		Command: "forj",
		CWD:     root,
	})
	if err != nil {
		t.Fatalf("write mcp config: %v", err)
	}

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	got := string(content)
	for _, want := range []string{`"theme": "GitHub"`, `"mcpServers"`, `"goforj-atlas"`, `"atlas:mcp"`} {
		if !strings.Contains(got, want) {
			t.Fatalf("settings missing %q:\n%s", want, got)
		}
	}
}

func TestJSONAdaptersPreserveUnrelatedMCPServers(t *testing.T) {
	tests := []struct {
		name  string
		agent Agent
		key   string
	}{
		{name: "claude", agent: Claude, key: "mcpServers"},
		{name: "copilot", agent: Copilot, key: "servers"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			path := test.agent.MCPConfigPath(root)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatalf("mkdir config dir: %v", err)
			}
			fixture := `{"theme":"dark","` + test.key + `":{"other":{"command":"other"}}}`
			if err := os.WriteFile(path, []byte(fixture), 0o644); err != nil {
				t.Fatalf("write fixture: %v", err)
			}
			server := MCPServerConfig{Name: "goforj-atlas", Command: "forj", CWD: "."}
			if err := applyTestMCPConfig(test.agent, root, true, server); err != nil {
				t.Fatalf("write MCP config: %v", err)
			}
			if err := applyTestMCPConfig(test.agent, root, false, server); err != nil {
				t.Fatalf("remove MCP config: %v", err)
			}
			got := string(mustReadAgentFile(t, path))
			for _, want := range []string{`"theme": "dark"`, `"other"`, `"command": "other"`} {
				if !strings.Contains(got, want) {
					t.Fatalf("config missing %q after merge and removal:\n%s", want, got)
				}
			}
			if strings.Contains(got, "goforj-atlas") {
				t.Fatalf("Atlas server remained after removal:\n%s", got)
			}
		})
	}
}

func TestCodexMCPConfigPreservesUnrelatedTables(t *testing.T) {
	root := t.TempDir()
	path := Codex.MCPConfigPath(root)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir config dir: %v", err)
	}
	fixture := "# keep this\n[features]\nweb_search = true\n\n[mcp_servers.other]\ncommand = \"other\"\n\n[mcp_servers.goforj-atlas]\ncommand = \"forj\"\nrequired = true\n"
	if err := os.WriteFile(path, []byte(fixture), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	server := MCPServerConfig{Name: "goforj-atlas", Command: "forj", CWD: "."}
	if err := applyTestMCPConfig(Codex, root, true, server); err != nil {
		t.Fatalf("write MCP config: %v", err)
	}
	written := string(mustReadAgentFile(t, path))
	if strings.Contains(written, "required = true") {
		t.Fatalf("Codex MCP update retained the old startup requirement:\n%s", written)
	}
	if err := applyTestMCPConfig(Codex, root, false, server); err != nil {
		t.Fatalf("remove MCP config: %v", err)
	}
	got := string(mustReadAgentFile(t, path))
	for _, want := range []string{"# keep this", "[features]", "web_search = true", "[mcp_servers.other]"} {
		if !strings.Contains(got, want) {
			t.Fatalf("config missing %q after merge and removal:\n%s", want, got)
		}
	}
	if strings.Contains(got, "goforj-atlas") {
		t.Fatalf("Atlas table remained after removal:\n%s", got)
	}
}

// mustReadAgentFile reads a test fixture or stops the test at the point of failure.
func mustReadAgentFile(t *testing.T, path string) []byte {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return content
}

// applyTestMCPConfig exercises the same planning and publication steps used by the installer.
func applyTestMCPConfig(agent Agent, root string, install bool, cfg MCPServerConfig) error {
	edit, err := PlanMCPConfig(agent, root, cfg, install)
	if err != nil {
		return err
	}
	return edit.Apply()
}

// TestDoctorChecksNativeLauncher verifies registration, arguments and enabled state independently of file existence.
func TestDoctorChecksNativeLauncher(t *testing.T) {
	for _, agent := range Builtins() {
		t.Run(agent.Name(), func(t *testing.T) {
			root := t.TempDir()
			cfg := DefaultMCPServerConfig()
			path := agent.MCPConfigPath(root)
			if ok, err := ProjectMCPConfigured(agent, root); err != nil || ok {
				t.Fatalf("missing: %t, %v", ok, err)
			}
			if err := applyTestMCPConfig(agent, root, true, cfg); err != nil {
				t.Fatal(err)
			}
			if ok, err := ProjectMCPConfigured(agent, root); err != nil || !ok {
				t.Fatalf("installed: %t, %v", ok, err)
			}
			orig := string(mustReadAgentFile(t, path))
			for _, bad := range []string{strings.Replace(orig, cfg.Name, "other", 1), strings.Replace(orig, "atlas:mcp", "atlas:doctor", 1), strings.Replace(orig, "\"forj\"", "\"unavailable\"", 1)} {
				if err := os.WriteFile(path, []byte(bad), 0o644); err != nil {
					t.Fatal(err)
				}
				if ok, err := ProjectMCPConfigured(agent, root); err != nil || ok {
					t.Fatalf("unregistered launcher: %t, %v", ok, err)
				}
			}
			if agent == Codex {
				if err := os.WriteFile(path, []byte(orig+"enabled = false\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				if ok, err := ProjectMCPConfigured(agent, root); err != nil || ok {
					t.Fatalf("disabled: %t, %v", ok, err)
				}
			}
			if err := os.WriteFile(path, []byte("invalid !"), 0o644); err != nil {
				t.Fatal(err)
			}
			if ok, err := ProjectMCPConfigured(agent, root); ok || err == nil {
				t.Fatalf("invalid: %t, %v", ok, err)
			}
		})
	}
}

// TestMCPConfigUpdatesPreserveNativeValues exercises quoted TOML tables and full-size JSON numbers.
func TestMCPConfigUpdatesPreserveNativeValues(t *testing.T) {
	root := t.TempDir()
	cfg := DefaultMCPServerConfig()
	other := "[mcp_servers.other] # other server\ncommand = \"other\"\nnotes = \"\"\"\n[mcp_servers.goforj-atlas]\n\"\"\"\n"
	fixture := "[mcp_servers.'goforj-atlas'] # managed\ncommand = \"old\"\n" + other
	path := Codex.MCPConfigPath(root)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(fixture), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := applyTestMCPConfig(Codex, root, true, cfg); err != nil {
		t.Fatal(err)
	}
	if err := applyTestMCPConfig(Codex, root, false, cfg); err != nil {
		t.Fatal(err)
	}
	if got := string(mustReadAgentFile(t, path)); !strings.Contains(got, other) || strings.Contains(got, "old") {
		t.Fatalf("unrelated table changed: %s", got)
	}
	path = Claude.MCPConfigPath(root)
	original := "{\"limit\":9007199254740993}"
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := applyTestMCPConfig(Claude, root, false, cfg); err != nil {
		t.Fatal(err)
	}
	if got := string(mustReadAgentFile(t, path)); got != original {
		t.Fatalf("unowned config changed: %s", got)
	}
	if err := applyTestMCPConfig(Claude, root, true, cfg); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(mustReadAgentFile(t, path)), "9007199254740993") {
		t.Fatal("lost integer precision")
	}
	for _, bad := range []string{"null", "{", "{\"mcpServers\":null}", "{\"mcpServers\":9}"} {
		if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := applyTestMCPConfig(Claude, root, true, cfg); err == nil {
			t.Fatalf("accepted %s", bad)
		}
		if string(mustReadAgentFile(t, path)) != bad {
			t.Fatal("rewrote invalid JSON")
		}
	}
}

// TestInlineCodexServerMap keeps an inline map valid through install, refresh, and removal.
func TestInlineCodexServerMap(t *testing.T) {
	root := t.TempDir()
	path := Codex.MCPConfigPath(root)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	fixture := "mcp_servers = { other = { command = 'other' } } # keep\nmodel = 'local'\n"
	if err := os.WriteFile(path, []byte(fixture), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, install := range []bool{true, true, false} {
		if err := applyTestMCPConfig(Codex, root, install, DefaultMCPServerConfig()); err != nil {
			t.Fatal(err)
		}
		if ok, err := ProjectMCPConfigured(Codex, root); err != nil || ok != install {
			t.Fatalf("registration: %v, %v", ok, err)
		}
		got := string(mustReadAgentFile(t, path))
		if !strings.Contains(got, "other") || !strings.Contains(got, "# keep\nmodel = 'local'") {
			t.Fatal(got)
		}
	}
}

// TestCodexEvaluationToolchain confines the local executable override to evaluation servers.
func TestCodexEvaluationToolchain(t *testing.T) {
	for _, initial := range []string{"", "mcp_servers = {}\n"} {
		server := DefaultMCPServerConfig()
		server.LocalToolchain = true
		configured, err := updateTOMLServer(initial, server, true)
		if err != nil || !strings.Contains(configured, "GOFORJ_TOOLCHAIN") || !strings.Contains(configured, "local") {
			t.Fatalf("evaluation config = %q, %v", configured, err)
		}
		normal, err := updateTOMLServer(configured, DefaultMCPServerConfig(), true)
		if err != nil || strings.Contains(normal, "GOFORJ_TOOLCHAIN") {
			t.Fatalf("project config = %q, %v", normal, err)
		}
	}
}
