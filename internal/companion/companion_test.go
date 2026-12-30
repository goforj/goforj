package companion

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
)

// TestFrameworkVersion distinguishes a published framework from a checkout or local replacement.
func TestFrameworkVersion(t *testing.T) {
	const version = "v0.47.9"
	for _, tc := range []struct {
		name string
		info debug.BuildInfo
		want string
	}{
		{"installer", debug.BuildInfo{Main: debug.Module{Path: "goforj.dev/forj", Version: "v0.1.0"}, Deps: []*debug.Module{{Path: "goforj.dev", Version: version}}}, version},
		{"replacement", debug.BuildInfo{Deps: []*debug.Module{{Path: "goforj.dev", Version: version, Replace: &debug.Module{Path: "../checkout"}}}}, ""},
		{"direct", debug.BuildInfo{Path: "goforj.dev/cmd/forj", Main: debug.Module{Path: "goforj.dev", Version: version}}, version},
		{"checkout", debug.BuildInfo{Path: "goforj.dev/cmd/forj", Main: debug.Module{Path: "goforj.dev", Version: version}, Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: "abc"}}}, ""},
		{"unpublished", debug.BuildInfo{Main: debug.Module{Path: "goforj.dev", Version: "(devel)"}}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := frameworkVersion(&tc.info); got != tc.want {
				t.Fatalf("version = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestReleaseCache checks offline reuse without consulting the caller's project.
func TestReleaseCache(t *testing.T) {
	cache := t.TempDir()
	name := "backup"
	binary := name
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	path := filepath.Join(cache, runtime.GOOS+"-"+runtime.GOARCH, "v1.2.3", binary)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("cached"), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	got, err := prepare(ctx, name, "v1.2.3", "", cache)
	if err != nil {
		t.Fatal(err)
	}
	if got != path {
		t.Fatalf("wrong cached version: %s", got)
	}
	if _, err := prepare(ctx, name, "v1.2.4", "", cache); err == nil {
		t.Fatal("a different version reused the cached helper")
	}
}

// TestCheckoutBuild checks local source selection, CGO isolation and cache invalidation.
func TestCheckoutBuild(t *testing.T) {
	root, cache := t.TempDir(), t.TempDir()
	dir := filepath.Join(root, "cmd", "forj-probe")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for path, text := range map[string]string{
		filepath.Join(root, "go.mod"): "module example.com/probe\n\ngo 1.24\n",
		filepath.Join(dir, "main.go"): "//go:build !cgo\n\npackage main\nfunc main(){println(\"ready\")}\n",
	} {
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	path, err := prepare(t.Context(), "forj-probe", "", root, cache)
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(path).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "ready" {
		t.Fatalf("run: %v %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\nfunc main(){println(\"changed\")}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	same, err := prepare(t.Context(), "forj-probe", "", root, cache)
	if err != nil || same != path {
		t.Fatalf("refresh: %s %v", same, err)
	}
	out, err = exec.Command(path).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "changed" {
		t.Fatalf("stale helper: %v %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := prepare(t.Context(), "forj-probe", "", root, cache); err == nil || got != "" {
		t.Fatal("a failed build must not dispatch the stale helper")
	}
}

// TestCommandDiagnostics keeps live test output separate from errors returned to fallback callers.
func TestCommandDiagnostics(t *testing.T) {
	const invalid = "forj-unknown-subcommand"
	command := func() *exec.Cmd { return exec.CommandContext(t.Context(), goTool, invalid) }
	var stderr strings.Builder
	err := execute(t.Context(), "test", command(), &stderr)
	if err == nil || !strings.Contains(stderr.String(), invalid) || strings.Contains(err.Error(), invalid) {
		t.Fatalf("streamed stderr = %q, error = %v", stderr.String(), err)
	}
	err = execute(t.Context(), "atlas", command(), nil)
	if err == nil || !strings.Contains(err.Error(), invalid) {
		t.Fatalf("captured error = %v", err)
	}
}

// TestPinnedToolCache checks that a warm dev build never calls the module resolver.
func TestPinnedToolCache(t *testing.T) {
	cache := t.TempDir()
	calls := 0
	prepare := func() (string, error) {
		return prepareTool(t.Context(), "ormgen", "v1.0.0", "", cache, "example.com/ormgen", func() error {
			calls++
			return os.ErrInvalid
		})
	}
	if _, err := prepare(); err != os.ErrInvalid {
		t.Fatalf("download failure lost: %v", err)
	}
	bin := filepath.Join(cache, runtime.GOOS+"-"+runtime.GOARCH, "v1.0.0", "ormgen")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if err := os.WriteFile(bin, []byte("cached"), 0700); err != nil {
		t.Fatal(err)
	}
	if got, err := prepare(); err != nil || got != bin || calls != 1 {
		t.Fatalf("path %s, %d downloads: %v", got, calls, err)
	}
}
