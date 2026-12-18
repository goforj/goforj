package install

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestGlobalDiscoveryLifecycle checks consent and byte preservation outside a Project.
func TestGlobalDiscoveryLifecycle(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("HOME", root)
	isolateDiscovery(t)
	t.Setenv("CODEX_HOME", "")
	path := filepath.Join(root, ".codex", "AGENTS.md")
	for _, run := range []func() error{
		(&DoctorCmd{Global: true}).Run,
		(&InstallCmd{Global: true, DryRun: true}).Run,
		(&UpdateCmd{Global: true}).Run,
		(&InstallCmd{Global: true, Remove: true}).Run,
	} {
		if err := run(); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
			t.Fatalf("unexpected setup: %v", err)
		}
	}
	install := &InstallCmd{Global: true, Agent: []string{"codex"}}
	if err := install.Run(); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("permissions: %v %v", info, err)
	}
	original := "\r\n# My rules\r\nKeep this"
	writeFile(t, path, original)
	if err := os.Chmod(path, 0640); err != nil {
		t.Fatal(err)
	}
	read := func() string {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if err := install.Run(); err != nil {
		t.Fatal(err)
	}
	first := read()
	for _, part := range []string{".goforj.yml", "AGENTS.md", ".agents/skills/", "Atlas MCP", "dependency injection", "Project root", original} {
		if !strings.Contains(first, part) {
			t.Errorf("missing %q", part)
		}
	}
	if strings.Contains(strings.ReplaceAll(first, "\r\n", ""), "\n") {
		t.Fatal("mixed newlines")
	}
	if err := install.Run(); err != nil || read() != first {
		t.Fatalf("reinstall: %v", err)
	}
	stale := strings.Replace(first, "GoForj Projects", "Old guidance", 1)
	writeFile(t, path, stale)
	if err := (&DoctorCmd{Global: true}).Run(); err != nil || read() != stale {
		t.Fatalf("doctor: %v", err)
	}
	if err := (&UpdateCmd{Global: true}).Run(); err != nil || read() != first {
		t.Fatalf("refresh: %v", err)
	}
	if err := (&InstallCmd{Global: true, Remove: true, DryRun: true}).Run(); err != nil || read() != first {
		t.Fatalf("preview removal: %v", err)
	}
	writeFile(t, filepath.Join(root, ".codex", "AGENTS.override.md"), "override")
	if err := install.Run(); err == nil {
		t.Fatal("ignored override")
	}
	if err := (&InstallCmd{Global: true, Remove: true}).Run(); err != nil || read() != original {
		t.Fatalf("remove: %v", err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0640 {
		t.Fatalf("permissions: %v %v", info, err)
	}
}

// TestGlobalDiscoveryRefusesAmbiguousEdits keeps invalid requests away from user instructions.
func TestGlobalDiscoveryRefusesAmbiguousEdits(t *testing.T) {
	home := t.TempDir()
	isolateDiscovery(t)
	t.Setenv("CODEX_HOME", home)
	for _, run := range []func() error{
		(&InstallCmd{Remove: true}).Run,
		(&InstallCmd{Global: true, AllAgents: true, Agent: []string{"codex"}}).Run,
		(&InstallCmd{Global: true, NoGlobal: true}).Run,
		(&UpdateCmd{Global: true, NoGlobal: true}).Run,
		(&InstallCmd{Global: true, Agent: []string{"codex", "unknown"}}).Run,
		(&InstallCmd{Global: true, MCP: new(bool)}).Run,
		(&UpdateCmd{Global: true, Discover: true}).Run,
	} {
		if err := run(); err == nil {
			t.Fatal("expected incompatible option error")
		}
	}
	path := filepath.Join(home, "AGENTS.md")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("unexpected instructions")
	}
	install := &InstallCmd{Global: true, Agent: []string{"codex"}}
	writeFile(t, path, "<!-- goforj-atlas-discovery:start -->")
	if err := install.Run(); err == nil {
		t.Fatal("accepted broken marker")
	}
	if err := os.Symlink(path, filepath.Join(home, "AGENTS.override.md")); err != nil {
		t.Fatal(err)
	}
	if err := install.Run(); err == nil || !strings.Contains(err.Error(), "regular file") {
		t.Fatalf("override link: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other", path); err != nil {
		t.Fatal(err)
	}
	if err := (&InstallCmd{Global: true, Remove: true}).Run(); err == nil {
		t.Fatal("accepted symlink")
	}
	t.Setenv("CODEX_HOME", "relative")
	if err := install.Run(); err == nil {
		t.Fatal("accepted relative home")
	}
}

// TestProjectDiscoveryDefaults covers a fresh clone, per-command opt-outs and blocked user files.
func TestProjectDiscoveryDefaults(t *testing.T) {
	t.Chdir(t.TempDir())
	home := t.TempDir()
	isolateDiscovery(t)
	t.Setenv("CODEX_HOME", home)
	path := filepath.Join(home, "AGENTS.md")
	writeFile(t, ".goforj.yml", "project_name: demo\nmodule_name: example.com/demo\nrender:\n  components:\n    cli: true\n")
	InstallDiscovery(nil, false, false)
	for _, run := range []func() error{
		(&InstallCmd{Agent: []string{"codex"}, NoGlobal: true}).Run,
		(&UpdateCmd{NoGlobal: true}).Run,
		(&UpdateCmd{DryRun: true}).Run,
	} {
		if err := run(); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("unexpected user file: %v", err)
		}
	}
	if err := (&UpdateCmd{}).Run(); err != nil {
		t.Fatal(err)
	}
	assertContains(t, path, "goforj-atlas-discovery:start")
	writeFile(t, path, "<!-- goforj-atlas-discovery:start -->")
	output := captureStderr(t, func() {
		if err := (&InstallCmd{Agent: []string{"codex"}}).Run(); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.Contains(output, "skipped user-wide discovery") {
		t.Fatalf("missing warning: %s", output)
	}
	assertContains(t, "AGENTS.md", "GoForj Atlas")
}

// isolateDiscovery prevents CLI tests from reading or updating developer instructions.
func isolateDiscovery(t *testing.T) {
	t.Helper()
	t.Setenv("OPENCODE_DISABLE_CLAUDE_CODE_PROMPT", "1")
	for _, env := range []string{"CODEX_HOME", "CLAUDE_CONFIG_DIR", "GEMINI_CLI_HOME", "COPILOT_HOME", "XDG_CONFIG_HOME"} {
		t.Setenv(env, t.TempDir())
	}
}

// TestDiscoveryAcrossClients exercises stale and duplicate sections with surrounding personal guidance.
func TestDiscoveryAcrossClients(t *testing.T) {
	isolateDiscovery(t)
	paths := []string{
		filepath.Join(os.Getenv("CODEX_HOME"), "AGENTS.md"),
		filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "CLAUDE.md"),
		filepath.Join(os.Getenv("GEMINI_CLI_HOME"), ".gemini", "GEMINI.md"),
		filepath.Join(os.Getenv("COPILOT_HOME"), "instructions", "goforj-atlas.instructions.md"),
		filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "opencode", "AGENTS.md"),
	}
	const start = "<!-- goforj-atlas-discovery:start -->"
	const end = "<!-- goforj-atlas-discovery:end -->"
	read := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	install := &InstallCmd{Global: true, AllAgents: true}
	if err := install.Run(); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(read(paths[3]), "---\napplyTo: \"**/*\"\n---\n"+start) {
		t.Fatal("missing Copilot front matter")
	}
	originals := map[string]string{}
	for _, path := range paths {
		rule := read(path)
		if strings.Count(rule, start) != 1 || strings.Count(rule, end) != 1 {
			t.Fatalf("missing anchors at %s", path)
		}
		originals[path] = rule
		stale := strings.Replace(rule, "GoForj Projects", "obsolete", 1)
		writeFile(t, path, stale+"Personal note\n"+start+"\nold\n"+end+"\nTail")
	}
	if err := (&UpdateCmd{Global: true}).Run(); err != nil {
		t.Fatal(err)
	}
	if err := install.Run(); err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		if read(path) != originals[path]+"Personal note\nTail" {
			t.Fatalf("incorrect refresh at %s", path)
		}
	}
	if err := (&InstallCmd{Global: true, Remove: true}).Run(); err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		header, _, _ := strings.Cut(originals[path], start)
		if read(path) != header+"Personal note\nTail" {
			t.Fatalf("incorrect removal at %s", path)
		}
	}
}

// TestDiscoveryPartialConflict keeps a malformed file isolated from other selected clients.
func TestDiscoveryPartialConflict(t *testing.T) {
	isolateDiscovery(t)
	path := filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "CLAUDE.md")
	writeFile(t, path, "<!-- goforj-atlas-discovery:end -->")
	err := (&InstallCmd{Global: true, Agent: []string{"claude", "gemini", "gemini"}}).Run()
	if err == nil || !strings.Contains(err.Error(), "unmatched") {
		t.Fatalf("expected marker conflict, got %v", err)
	}
	assertContains(t, filepath.Join(os.Getenv("GEMINI_CLI_HOME"), ".gemini", "GEMINI.md"), "GoForj Projects")
	if _, err := os.Stat(filepath.Join(os.Getenv("CODEX_HOME"), "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatal("unexpected Codex file")
	}
}

// TestDiscoveryDetectsExistingCustomHome covers user-level setup launched outside a Project.
func TestDiscoveryDetectsExistingCustomHome(t *testing.T) {
	isolateDiscovery(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	t.Chdir(t.TempDir())
	path := filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "CLAUDE.md")
	writeFile(t, path, "My notes")
	if err := (&InstallCmd{Global: true}).Run(); err != nil {
		t.Fatal(err)
	}
	assertContains(t, path, "GoForj Projects")
	assertContains(t, path, "My notes")
	t.Setenv("CLAUDE_CONFIG_DIR", "relative")
	if err := (&InstallCmd{Global: true}).Run(); err == nil {
		t.Fatal("accepted a relative configuration directory")
	}
}

// TestOpenCodeClaudeFallback keeps the active Claude profile intact during OpenCode setup.
func TestOpenCodeClaudeFallback(t *testing.T) {
	isolateDiscovery(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("OPENCODE_DISABLE_CLAUDE_CODE", "")
	t.Setenv("OPENCODE_DISABLE_CLAUDE_CODE_PROMPT", "")
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	fallback := filepath.Join(home, ".claude", "CLAUDE.md")
	path := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "opencode", "AGENTS.md")
	preview := &InstallCmd{Global: true, Agent: []string{"opencode", "claude"}, DryRun: true}
	if err := preview.Run(); err != nil {
		t.Fatal(err)
	}
	writeFile(t, fallback, "Personal rules")
	if err := preview.Run(); err != nil {
		t.Fatal(err)
	}
	install := &InstallCmd{Global: true, Agent: []string{"opencode"}}
	if err := install.Run(); err == nil || !strings.Contains(err.Error(), "would hide") {
		t.Fatalf("expected conflict: %v", err)
	}
	if readFile(t, fallback) != "Personal rules" {
		t.Fatal("changed Claude profile")
	}
	if err := (&DoctorCmd{Global: true}).Run(); err != nil {
		t.Fatal(err)
	}
	if err := (&UpdateCmd{Global: true, Agent: install.Agent}).Run(); err != nil {
		t.Fatal(err)
	}
	if err := (&InstallCmd{Global: true, Agent: []string{"opencode", "claude"}}).Run(); err != nil {
		t.Fatal(err)
	}
	if err := install.Run(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("shadowed inherited instructions")
	}
	if err := (&UpdateCmd{Global: true, AllAgents: true, DryRun: true}).Run(); err != nil {
		t.Fatal(err)
	}
	writeFile(t, fallback, "<!-- goforj-atlas-discovery:start -->")
	if err := install.Run(); err == nil {
		t.Fatal("ignored malformed inherited section")
	}
	t.Setenv("OPENCODE_DISABLE_CLAUDE_CODE", "1")
	if err := install.Run(); err != nil {
		t.Fatal(err)
	}
	assertContains(t, path, "GoForj Projects")
}

// TestDiscoverySessionHint distinguishes real profile changes from previews and repeat installs.
func TestDiscoverySessionHint(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		existing             string
		dry, router, changed bool
		want                 string
	}{
		{"preview", "", true, true, false, "Would install Codex Atlas router"},
		{"guidance only", "", false, false, true, "Added or refreshed GoForj discovery"},
		{"add router", "guidance", false, true, true, "Updated Codex Atlas router"},
		{"already current", "both", false, true, false, "Codex discovery: current"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolateDiscovery(t)
			selected := []string{"codex"}
			if tc.existing != "" {
				InstallDiscoveryTo(io.Discard, selected, false, tc.existing == "both")
			}
			var details strings.Builder
			changed := InstallDiscoveryTo(&details, selected, tc.dry, tc.router)
			if changed != tc.changed || !strings.Contains(details.String(), tc.want) {
				t.Fatalf("changed=%t, details=%q", changed, details.String())
			}
		})
	}
}
