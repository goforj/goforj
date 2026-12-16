package install

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"goforj.dev/internal/testkit"
)

func TestInstallCmdWritesDefaultCodexFiles(t *testing.T) {
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	writeFile(t, ".goforj.yml", `
project_name: demo
module_name: example.com/demo
render:
  goforj_version: 0.18.0
  components:
    cli: true
`)

	cmd := &InstallCmd{Agent: []string{"codex"}, NoInteraction: true}
	if err := cmd.Run(); err != nil {
		t.Fatalf("run install: %v", err)
	}

	assertContains(t, filepath.Join(os.Getenv("CODEX_HOME"), "AGENTS.md"), "goforj-atlas-discovery:start")
	assertContains(t, "AGENTS.md", "GoForj Atlas")
	assertContains(t, filepath.Join(".codex", "config.toml"), "atlas:mcp")
	assertContains(t, filepath.Join(".codex", "config.toml"), `cwd = "."`)
	assertContains(t, filepath.Join(".agents", "skills", "goforj-make-commands", "SKILL.md"), "forj <app> make:*")
	assertContains(t, filepath.Join(".goforj", "atlas.json"), `"codex"`)
}

func TestInstallCmdDryRunDoesNotWriteFiles(t *testing.T) {
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	writeFile(t, ".goforj.yml", `
project_name: demo
module_name: example.com/demo
render:
  components:
    cli: true
`)

	cmd := &InstallCmd{Agent: []string{"codex"}, NoInteraction: true, DryRun: true}
	if err := cmd.Run(); err != nil {
		t.Fatalf("run dry install: %v", err)
	}
	if _, err := os.Stat("AGENTS.md"); !os.IsNotExist(err) {
		t.Fatalf("dry run wrote AGENTS.md: %v", err)
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("CODEX_HOME"), "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatalf("dry run wrote user instructions: %v", err)
	}
}

func TestInstallCmdWritesGeminiFiles(t *testing.T) {
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	writeFile(t, ".goforj.yml", `
project_name: demo
module_name: example.com/demo
render:
  goforj_version: 0.18.0
  components:
    cli: true
`)

	cmd := &InstallCmd{Agent: []string{"gemini"}, NoInteraction: true}
	if err := cmd.Run(); err != nil {
		t.Fatalf("run install: %v", err)
	}

	assertContains(t, "GEMINI.md", "GoForj Atlas")
	assertContains(t, filepath.Join(".gemini", "settings.json"), "atlas:mcp")
	assertContains(t, filepath.Join(".gemini", "skills", "goforj-make-commands", "SKILL.md"), "forj <app> make:*")
	assertContains(t, filepath.Join(".goforj", "atlas.json"), `"gemini"`)
}

func TestDoctorCmdReportsAtlasStatus(t *testing.T) {
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	writeFile(t, ".goforj.yml", `
project_name: demo
module_name: example.com/demo
render:
  goforj_version: 0.18.0
  components:
    cli: true
`)
	if err := (&InstallCmd{Agent: []string{"codex"}, NoInteraction: true}).Run(); err != nil {
		t.Fatalf("run install: %v", err)
	}

	output := testkit.CaptureStdout(t, func() {
		cmd := &DoctorCmd{probe: func(context.Context, string) mcpProbeResult {
			return mcpProbeResult{Executable: true, Protocol: true, Tools: 29, Ready: true}
		}}
		if err := cmd.Run(); err != nil {
			t.Fatalf("run doctor: %v", err)
		}
	})
	if !strings.Contains(output, "Atlas installed: true") || !strings.Contains(output, "Agent codex: configured=true") || !strings.Contains(output, "mcp_config=true") || !strings.Contains(output, "ready=true") || !strings.Contains(output, "Skills:") {
		t.Fatalf("unexpected doctor output:\n%s", output)
	}
}

// TestDoctorCmdReportsMCPProbeFailure keeps configuration presence distinct from runtime readiness.
func TestDoctorCmdReportsMCPProbeFailure(t *testing.T) {
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	writeFile(t, ".goforj.yml", "project_name: demo\n")
	if err := (&InstallCmd{Agent: []string{"codex"}, NoInteraction: true}).Run(); err != nil {
		t.Fatalf("run install: %v", err)
	}

	output := testkit.CaptureStdout(t, func() {
		cmd := &DoctorCmd{probe: func(context.Context, string) mcpProbeResult {
			return mcpProbeResult{Executable: true, Err: errors.New("handshake failed")}
		}}
		if err := cmd.Run(); err != nil {
			t.Fatalf("run doctor: %v", err)
		}
	})
	for _, want := range []string{"mcp_config=true", "ready=false", "Warning: Atlas MCP is not ready: handshake failed"} {
		if !strings.Contains(output, want) {
			t.Fatalf("doctor output missing %q:\n%s", want, output)
		}
	}
}

// captureStderr centralizes stderr capture so command guidance remains testable without changing production writers.
func captureStderr(t *testing.T, run func()) string {
	t.Helper()
	previous := os.Stderr
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe stderr: %v", err)
	}
	os.Stderr = write
	t.Cleanup(func() {
		os.Stderr = previous
	})

	run()
	if err := write.Close(); err != nil {
		t.Fatalf("close stderr pipe: %v", err)
	}
	content, err := io.ReadAll(read)
	if err != nil {
		t.Fatalf("read stderr pipe: %v", err)
	}
	return string(content)
}

// writeFile centralizes write file persistence for the surrounding workflow.
func writeFile(t *testing.T, path string, content string) {
	t.Helper()
	dir := filepath.Dir(path)
	if dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", path, err)
		}
	}
	if err := os.WriteFile(path, []byte(strings.TrimLeft(content, "\n")), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// TestDoctorDoesNotProbeAnUnregisteredLauncher prevents an unrelated MCP server from making Atlas appear ready.
func TestDoctorDoesNotProbeAnUnregisteredLauncher(t *testing.T) {
	root := writeGuidanceTestProject(t)
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Chdir(root)
	if err := (&InstallCmd{Agent: []string{"codex"}}).Run(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(".codex", "config.toml"), []byte("[mcp_servers.other]\ncommand = 'other'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := DoctorCmd{probe: func(context.Context, string) mcpProbeResult {
		t.Fatal("probed an unregistered launcher")
		return mcpProbeResult{}
	}}
	output := testkit.CaptureStdout(t, func() {
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.Contains(output, "mcp_config=false") || !strings.Contains(output, "forj atlas:update") || strings.Contains(output, "ready=true") {
		t.Fatal(output)
	}
}
