package companion

import (
	"archive/zip"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"goforj.dev/internal/launcher"
)

// TestReleaseInstall exercises real versioned installs against a private file proxy.
func TestReleaseInstall(t *testing.T) {
	proxy, cache, modules := t.TempDir(), t.TempDir(), t.TempDir()
	path := filepath.ToSlash(proxy)
	if runtime.GOOS == "windows" {
		path = "/" + path
	}
	t.Cleanup(launcher.Capture)
	t.Setenv("GOPROXY", (&url.URL{Scheme: "file", Path: path}).String())
	t.Setenv("GONOPROXY", "none")
	t.Setenv("GOSUMDB", "off")
	t.Setenv("GOMODCACHE", modules)
	launcher.Capture()
	t.Cleanup(func() {
		cmd := exec.Command(goTool, "clean", "-modcache")
		cmd.Dir = modules
		cmd.Env = append(os.Environ(), "GOMODCACHE="+modules, "GOFLAGS=")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("clean fixture: %v %s", err, out)
		}
	})

	const first, next = "v0.1.0", "v0.1.1"
	install := func(version string) (string, error) {
		return prepare(t.Context(), "probe", version, "", cache)
	}
	if _, err := install(first); err == nil {
		t.Fatal("missing release installed")
	}
	publishProbe(t, proxy, first)
	type result struct {
		path string
		err  error
	}
	results := make(chan result, 2)
	for range 2 {
		go func() {
			path, err := install(first)
			results <- result{path, err}
		}()
	}
	a, b := <-results, <-results
	if a.err != nil || b.err != nil || a.path != b.path {
		t.Fatalf("concurrent installs: %s %v, %s %v", a.path, a.err, b.path, b.err)
	}
	entries, err := os.ReadDir(filepath.Dir(a.path))
	if err != nil || len(entries) != 1 {
		t.Fatalf("unexpected staging files: %v %v", entries, err)
	}
	if err := os.Truncate(a.path, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := install(first); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		saved := a.path + ".old"
		if err := os.Rename(a.path, saved); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(saved, a.path); err != nil {
			t.Fatal(err)
		}
		if _, err := install(first); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(saved); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(a.path, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := install(first); err != nil {
			t.Fatal(err)
		}
	}
	publishProbe(t, proxy, next)
	upgraded, err := install(next)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ version, path string }{{first, a.path}, {next, upgraded}} {
		out, err := exec.Command(tc.path).CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != tc.version {
			t.Fatalf("expected %s, got %s (%v)", tc.version, out, err)
		}
	}
}

// publishProbe serves a self-contained module so the test needs no network or published tag.
func publishProbe(t *testing.T, proxy, version string) {
	t.Helper()
	dir := filepath.Join(proxy, "goforj.dev", "@v")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	const mod = "module goforj.dev\n\ngo 1.24\n"
	info := fmt.Sprintf(`{"Version":%q,"Time":"2026-01-01T00:00:00Z"}`, version)
	for name, data := range map[string]string{version + ".mod": mod, version + ".info": info, "list": version + "\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	file, err := os.Create(filepath.Join(dir, version+".zip"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	archive := zip.NewWriter(file)
	source := fmt.Sprintf("//go:build !cgo\n\npackage main\nfunc main(){println(%q)}\n", version)
	for name, content := range map[string]string{"go.mod": mod, "cmd/probe/main.go": source} {
		entry, err := archive.Create("goforj.dev@" + version + "/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
}
