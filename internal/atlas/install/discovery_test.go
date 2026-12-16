package install

import (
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
	t.Setenv("CODEX_HOME", home)
	for _, run := range []func() error{
		(&InstallCmd{Remove: true}).Run,
		(&InstallCmd{Global: true, AllAgents: true}).Run,
		(&InstallCmd{Global: true, Agent: []string{"claude"}}).Run,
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
	install := &InstallCmd{Global: true}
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

// TestDiscoveryHint limits the optional setup suggestion to Codex users.
func TestDiscoveryHint(t *testing.T) {
	if got := captureStderr(t, func() { PrintDiscoveryHint([]string{"claude"}) }); got != "" {
		t.Fatalf("unexpected hint %q", got)
	}
	if got := captureStderr(t, func() { PrintDiscoveryHint([]string{"claude", "codex"}) }); !strings.Contains(got, "forj atlas:install --global") {
		t.Fatalf("missing hint %q", got)
	}
}
