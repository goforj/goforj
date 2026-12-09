package testkit

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/goforj/goforj/internal/coredeps"
	"golang.org/x/mod/semver"
)

// TestPublishedForjProxyArchivesWorkingTree keeps release-fixture tests sensitive to local edits.
func TestPublishedForjProxyArchivesWorkingTree(t *testing.T) {
	root := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(path, body string) {
		t.Helper()
		target := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const modulePath = "github.com/goforj/goforj"
	const version = publishedFrameworkFixtureVersion
	const manifest = "module " + modulePath + "\n"
	run("init", "-q")
	write("go.mod", manifest)
	write("cmd/forj/main.go", "previous")
	write("retired.go", "removed")
	write(".gitignore", "/ignored/\n")
	run("add", "--", "go.mod", "cmd", "retired.go", ".gitignore")
	write("go.mod", manifest+"go 1.27.0\n")
	write("cmd/forj/main.go", "edited")
	write("clihelp/help.go", "new")
	write("nested/go.mod", "module example.com/nested\n")
	write("nested/local.go", "nested module")
	write("ignored/local.go", "ignored")
	if err := os.Remove(filepath.Join(root, "retired.go")); err != nil {
		t.Fatal(err)
	}

	proxy := t.TempDir()
	if err := writePublishedForjProxy(root, proxy, version); err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(proxy, modulePath, "@v")
	want := map[string]string{"go.mod": manifest + "go 1.27.0\n", ".gitignore": "/ignored/\n", "cmd/forj/main.go": "edited", "clihelp/help.go": "new"}
	mod, err := os.ReadFile(filepath.Join(directory, version+".mod"))
	if err != nil || string(mod) != want["go.mod"] {
		t.Fatalf("proxy manifest = %q, error %v", mod, err)
	}
	info, err := os.ReadFile(filepath.Join(directory, version+".info"))
	if err != nil {
		t.Fatal(err)
	}
	var metadata struct{ Version string }
	if err := json.Unmarshal(info, &metadata); err != nil || metadata.Version != version {
		t.Fatalf("proxy info = %s, error %v", info, err)
	}
	list, err := os.ReadFile(filepath.Join(directory, "list"))
	if err != nil || string(list) != version+"\n" {
		t.Fatalf("proxy version list = %q, %v", list, err)
	}
	archive, err := zip.OpenReader(filepath.Join(directory, version+".zip"))
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	got := make(map[string]string)
	for _, file := range archive.File {
		reader, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(reader)
		reader.Close()
		if err != nil {
			t.Fatal(err)
		}
		got[strings.TrimPrefix(file.Name, modulePath+"@"+version+"/")] = string(data)
	}
	if !maps.Equal(got, want) {
		t.Fatalf("archived files = %v, want %v", got, want)
	}
}

// TestPublishedForjProxyRejectsMissingSources identifies incomplete fixtures before building a CLI.
func TestPublishedForjProxyRejectsMissingSources(t *testing.T) {
	root := t.TempDir()
	proxy := t.TempDir()
	const version = publishedFrameworkFixtureVersion
	if err := writePublishedForjProxy(root, proxy, version); err == nil {
		t.Fatal("packaged a directory outside a Git checkout")
	}
	cmd := exec.Command("git", "-C", root, "init", "-q")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	if err := writePublishedForjProxy(root, proxy, version); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing go.mod: %v", err)
	}
}

// TestFileProxyURLPreservesPaths keeps proxy URLs usable with spaces and Windows drive paths.
func TestFileProxyURLPreservesPaths(t *testing.T) {
	for path, want := range map[string]string{"/tmp/module proxy": "file:///tmp/module%20proxy", "C:/module proxy": "file:///C:/module%20proxy"} {
		if got := fileProxyURL(path); got != want {
			t.Errorf("fileProxyURL(%q) = %q, want %q", path, got, want)
		}
	}
}

// TestPublishedFrameworkFixtureVersionSatisfiesMinimum keeps synthetic consumer requirements above the framework fallback.
func TestPublishedFrameworkFixtureVersionSatisfiesMinimum(t *testing.T) {
	if semver.Canonical(publishedFrameworkFixtureVersion) != publishedFrameworkFixtureVersion || semver.Compare(publishedFrameworkFixtureVersion, coredeps.FrameworkModuleMinimum) < 0 {
		t.Fatalf("fixture %s does not satisfy framework minimum %s", publishedFrameworkFixtureVersion, coredeps.FrameworkModuleMinimum)
	}
	if semver.Compare(publishedFrameworkFixtureVersion, "v0.45.6") >= 0 {
		t.Fatalf("fixture %s must remain a v0.45.6 prerelease", publishedFrameworkFixtureVersion)
	}
}
