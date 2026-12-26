package deploy

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestDeploymentTransfer keeps the current export and both recovery builds out of cleanup suggestions.
func TestDeploymentTransfer(t *testing.T) {
	t.Chdir(t.TempDir())
	build := func(letter string) string { return "image-" + strings.Repeat(letter, 64) }
	current, active, previous, extra, ports := build("a"), build("b"), build("c"), build("d"), build("e")
	stack := newDeploymentStack("shop")
	for _, name := range []string{"app", "migrate_app", portProxyService, "db"} {
		stack.Services[name] = map[string]any{}
	}
	stack.setImage("app", "./"+current, "amd64")
	stack.setImage(portProxyService, "./"+ports, "amd64")
	p := deploymentPlan{deploymentStack: &stack}
	files := p.transferFiles()
	if !slices.Equal(files, []string{".env", "compose.yaml", "forj.deploy.yml", current, ports}) {
		t.Fatal(files)
	}
	p.override = true
	if !slices.Contains(p.transferFiles(), "compose.override.yaml") {
		t.Fatal("missing override")
	}
	if got := unreferencedBuilds(files); len(got) != 0 {
		t.Fatal(got)
	}
	for _, name := range []string{current, active, previous, ports, extra, "image-manual", "work"} {
		if err := os.MkdirAll(filepath.Join(deploymentDir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(releaseHistoryPath), 0700); err != nil {
		t.Fatal(err)
	}
	h := deploymentHistory{Active: deploymentRelease{Manifest: "build: ./" + previous}}
	if err := h.record(deploymentRelease{Manifest: "build: ./" + active}); err != nil {
		t.Fatal(err)
	}
	if got := unreferencedBuilds(files); !slices.Equal(got, []string{extra}) {
		t.Fatal(got)
	}
	if err := os.WriteFile(releaseHistoryPath, []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := unreferencedBuilds(files); len(got) != 0 {
		t.Fatal(got)
	}
	if _, err := os.Stat(filepath.Join(deploymentDir, extra)); err != nil {
		t.Fatal(err)
	}
}

// TestDeploymentImageRecovery exercises partial copies of an existing portable release.
func TestDeploymentImageRecovery(t *testing.T) {
	const recipe, app = "FROM scratch\nCOPY app /app\n", "test executable"
	dir := t.TempDir()
	image := fmt.Sprintf("./image-%x", sha256.Sum256([]byte(recipe+app)))
	target := filepath.Join(dir, image)
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	stage := func() error {
		t.Helper()
		src, err := os.MkdirTemp(dir, ".build-")
		if err != nil {
			t.Fatal(err)
		}
		binary := filepath.Join(src, "binary")
		write(binary, app)
		got, err := stageDeploymentImage(dir, src, binary, recipe)
		if err == nil && got != image {
			t.Fatalf("image name changed from %q to %q", image, got)
		}
		return err
	}
	if err := stage(); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(target, "notes"), "keep")
	for _, missing := range [][]string{nil, {"app"}, {"Dockerfile"}, {"Dockerfile", "app"}} {
		for _, name := range missing {
			if err := os.Remove(filepath.Join(target, name)); err != nil {
				t.Fatal(err)
			}
		}
		if err := stage(); err != nil {
			t.Fatalf("repair %v: %v", missing, err)
		}
		for name, want := range map[string]string{"app": app, "Dockerfile": recipe, "notes": "keep"} {
			if got, err := os.ReadFile(filepath.Join(target, name)); err != nil || string(got) != want {
				t.Fatalf("after restoring %v, %s = %q: %v", missing, name, got, err)
			}
		}
	}
	// A changed Dockerfile must block the repair before it adds a missing executable.
	dockerfile := filepath.Join(target, "Dockerfile")
	binary := filepath.Join(target, "app")
	write(dockerfile, "local edit")
	if err := os.Remove(binary); err != nil {
		t.Fatal(err)
	}
	if err := stage(); err == nil || !strings.Contains(err.Error(), "Move the directory aside") {
		t.Fatalf("expected a recovery instruction for a modified image, got %v", err)
	}
	if _, err := os.Stat(binary); !os.IsNotExist(err) {
		t.Fatalf("partially repaired a changed context: %v", err)
	}
	if got, err := os.ReadFile(dockerfile); err != nil || string(got) != "local edit" {
		t.Fatalf("lost a local edit: %q, %v", got, err)
	}
	write(dockerfile, recipe)
	write(binary, "")
	if err := stage(); err == nil || !strings.Contains(err.Error(), "nonempty regular file") {
		t.Fatalf("accepted a truncated executable: %v", err)
	}
}

// TestDeploymentImageConflicts keeps non-file entries and other directories out of a repair.
func TestDeploymentImageConflicts(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := deploymentImageName(dir, ""); !os.IsNotExist(err) {
		t.Fatalf("missing staging file: %v", err)
	}
	if err := os.Mkdir(filepath.Join(dir, "Dockerfile"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := installDeploymentImage(t.TempDir(), dir); err == nil || !strings.Contains(err.Error(), "regular file") {
		t.Fatalf("accepted a directory as a Dockerfile: %v", err)
	}
	dest := filepath.Join(dir, "occupied")
	if err := os.WriteFile(dest, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := installDeploymentImage(t.TempDir(), dest); err == nil || !strings.Contains(err.Error(), "image directory") {
		t.Fatalf("accepted a file as an image context: %v", err)
	}
	if got, err := os.ReadFile(dest); err != nil || string(got) != "keep" {
		t.Fatalf("overwrote the conflicting file: %q, %v", got, err)
	}
}
