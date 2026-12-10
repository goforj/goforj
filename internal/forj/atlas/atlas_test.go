package atlas

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/goforj/goforj/atlas/skills"
)

func TestInstallCmdWritesDefaultCodexFiles(t *testing.T) {
	root := t.TempDir()
	withWorkingDir(t, root)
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

	assertFileContains(t, "AGENTS.md", "GoForj Atlas")
	assertFileContains(t, filepath.Join(".codex", "config.toml"), "atlas:mcp")
	assertFileContains(t, filepath.Join(".codex", "config.toml"), `cwd = "."`)
	assertFileContains(t, filepath.Join(".agents", "skills", "goforj-make-commands", "SKILL.md"), "forj <app> make:*")
	assertFileContains(t, filepath.Join(".goforj", "atlas.json"), `"codex"`)
}

func TestInstallCmdDryRunDoesNotWriteFiles(t *testing.T) {
	root := t.TempDir()
	withWorkingDir(t, root)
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
}

func TestInstallCmdWritesGeminiFiles(t *testing.T) {
	root := t.TempDir()
	withWorkingDir(t, root)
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

	assertFileContains(t, "GEMINI.md", "GoForj Atlas")
	assertFileContains(t, filepath.Join(".gemini", "settings.json"), "atlas:mcp")
	assertFileContains(t, filepath.Join(".gemini", "skills", "goforj-make-commands", "SKILL.md"), "forj <app> make:*")
	assertFileContains(t, filepath.Join(".goforj", "atlas.json"), `"gemini"`)
}

func TestDoctorCmdReportsAtlasStatus(t *testing.T) {
	root := t.TempDir()
	withWorkingDir(t, root)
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

	output := captureStdout(t, func() {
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
	root := t.TempDir()
	withWorkingDir(t, root)
	writeFile(t, ".goforj.yml", "project_name: demo\n")
	if err := (&InstallCmd{Agent: []string{"codex"}, NoInteraction: true}).Run(); err != nil {
		t.Fatalf("run install: %v", err)
	}

	output := captureStdout(t, func() {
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

func TestListSkillsIncludesMakeCommands(t *testing.T) {
	if _, ok := skills.ByName("goforj-make-commands"); !ok {
		t.Fatal("expected built-in make command skill")
	}
}

func TestMakeSkillCmdCreatesProjectSkill(t *testing.T) {
	root := t.TempDir()
	withWorkingDir(t, root)

	cmd := &MakeSkillCmd{Name: "checkout-rules"}
	if err := cmd.Run(); err != nil {
		t.Fatalf("run make skill: %v", err)
	}

	assertFileContains(t, filepath.Join(".ai", "skills", "checkout-rules", "SKILL.md"), "Checkout Rules")
}

func TestListSkillsCmdIncludesProjectSkills(t *testing.T) {
	root := t.TempDir()
	withWorkingDir(t, root)
	writeFile(t, filepath.Join(".ai", "skills", "checkout-rules", "SKILL.md"), "# Checkout Rules\n")

	got := captureStdout(t, func() {
		cmd := &ListSkillsCmd{}
		if err := cmd.Run(); err != nil {
			t.Fatalf("run list skills: %v", err)
		}
	})
	if !strings.Contains(got, "Built-in skills:") || !strings.Contains(got, "Project skills:") || !strings.Contains(got, "checkout-rules") {
		t.Fatalf("unexpected list skills output:\n%s", got)
	}
}

// captureStdout centralizes capture stdout behavior so callers follow the same contract.
func captureStdout(t *testing.T, run func()) string {
	t.Helper()
	previous := os.Stdout
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe stdout: %v", err)
	}
	os.Stdout = write
	t.Cleanup(func() {
		os.Stdout = previous
	})

	run()
	if err := write.Close(); err != nil {
		t.Fatalf("close stdout pipe: %v", err)
	}
	content, err := io.ReadAll(read)
	if err != nil {
		t.Fatalf("read stdout pipe: %v", err)
	}
	return string(content)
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

// withWorkingDir centralizes with working dir behavior so callers follow the same contract.
func withWorkingDir(t *testing.T, dir string) {
	t.Helper()
	previous, err := os.Getwd()
	if err != nil {
		t.Fatalf("get cwd: %v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(previous); err != nil {
			t.Fatalf("restore cwd: %v", err)
		}
	})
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

// assertFileContains centralizes assert file contains behavior so callers follow the same contract.
func assertFileContains(t *testing.T, path string, want string) {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if !strings.Contains(string(content), want) {
		t.Fatalf("%s missing %q:\n%s", path, want, string(content))
	}
}
