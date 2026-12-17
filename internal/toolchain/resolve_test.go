package toolchain

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestProjectVersion separates framework versions from libraries, replacements and scaffold stamps.
func TestProjectVersion(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct {
		body, want string
		bad        bool
	}{
		{"require goforj.dev/command v0.5.0", "", false},
		{"require goforj.dev v0.54.0", "v0.54.0", false},
		{"require goforj.dev v0.54.0\nreplace goforj.dev => goforj.dev v0.53.0", "v0.53.0", false},
		{"require goforj.dev v0.54.0\nreplace goforj.dev v0.53.0 => ../src", "v0.54.0", false},
		{"require goforj.dev v0.54.0\nreplace goforj.dev => ../src", "", true},
		{"require goforj.dev v0.54.0\nreplace goforj.dev => example.com/fork v0.1.0", "", true},
		{"require goforj.dev v0.52.1-0.20261214025028-226b9e839b23", "v0.52.1-0.20261214025028-226b9e839b23", false},
		{"require goforj.dev v0.52.1-dirty", "", true},
		{"require goforj.dev latest", "", true},
	} {
		if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/demo\n"+tc.body+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := ProjectVersion(root)
		if got != tc.want || (err != nil) != tc.bad {
			t.Errorf("%s: got %q, %v", tc.body, got, err)
		}
	}
}

// TestLocalToolchain requires an explicit choice before trusting a developer checkout.
func TestLocalToolchain(t *testing.T) {
	root := t.TempDir()
	for _, mode := range []string{"unknown", "auto", "local"} {
		t.Setenv("GOFORJ_TOOLCHAIN", mode)
		target, err := Resolve(t.Context(), root)
		if (err == nil) != (mode == "local") || target.Path != "" {
			t.Errorf("%s: %+v, %v", mode, target, err)
		}
	}
}

// TestCacheRejectsUnknownExecutables prevents execution of arbitrary binaries in a version directory.
func TestCacheRejectsUnknownExecutables(t *testing.T) {
	dir := t.TempDir()
	const pin = "v0.54.0"
	if err := os.Mkdir(filepath.Join(dir, pin), 0700); err != nil {
		t.Fatal(err)
	}
	name := "forj"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(dir, pin, name)
	if err := os.WriteFile(path, []byte("wrong binary"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := cached(t.Context(), dir, pin); err == nil || !strings.Contains(err.Error(), "inspect") {
		t.Fatalf("invalid binary: %v", err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := verify(exe, pin); err == nil {
		t.Fatal("unrelated Go executable accepted")
	}
	if err := verify(dir, pin); err == nil {
		t.Fatal("directory accepted")
	}
}

// TestInstallUnavailable checks that offline errors never substitute the host CLI.
func TestInstallUnavailable(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, pin := range []string{"v0.54.0", "v0.52.1-0.20261214025028-226b9e839b23"} {
		root := t.TempDir()
		if _, err := cached(t.Context(), root, pin); err == nil || !strings.Contains(err.Error(), pin) {
			t.Fatalf("missing installation error: %v", err)
		}
		if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
			t.Fatalf("left partial installation: %v, %v", entries, err)
		}
	}
}
