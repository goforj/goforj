package testkit

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestPublishedForjProxyArchivesCommit validates module metadata and archive contents from a linked checkout.
func TestPublishedForjProxyArchivesCommit(t *testing.T) {
	root, err := RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, ".git")); os.IsNotExist(err) {
		t.Skip("module archive validation requires a Git checkout")
	}
	proxy := t.TempDir()
	const version = "v0.0.0-integration"
	if err := writePublishedForjProxy(root, proxy, version); err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(proxy, "github.com/goforj/goforj/@v")
	want, err := exec.Command("git", "-C", root, "show", "HEAD:go.mod").Output()
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := os.ReadFile(filepath.Join(directory, version+".mod"))
	if err != nil || !bytes.Equal(manifest, want) {
		t.Fatalf("proxy manifest differs from HEAD: %v", err)
	}
	info, err := os.ReadFile(filepath.Join(directory, version+".info"))
	if err != nil {
		t.Fatal(err)
	}
	var metadata struct{ Version string }
	if err := json.Unmarshal(info, &metadata); err != nil {
		t.Fatal(err)
	}
	if metadata.Version != version {
		t.Fatalf("proxy version = %s", metadata.Version)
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
	found := false
	prefix := "github.com/goforj/goforj@" + version + "/"
	for _, file := range archive.File {
		if !strings.HasPrefix(file.Name, prefix) {
			t.Fatalf("invalid module path: %s", file.Name)
		}
		name := strings.TrimPrefix(file.Name, prefix)
		if strings.HasPrefix(name, ".git/") || name == "tools/renderwarm/go.mod" {
			t.Fatalf("archive includes excluded file: %s", name)
		}
		if name == "cmd/forj/main.go" {
			found = true
		}
	}
	if !found {
		t.Fatal("module archive omits the CLI")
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
