//go:build integration

package forj

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"goforj.dev/internal/testkit"
	"goforj.dev/project"
)

// TestDeploymentRenderFromSource exercises Linux packaging without requiring Docker in CI.
func TestDeploymentRenderFromSource(t *testing.T) {
	dir := t.TempDir()
	testkit.RenderProjectWithForj(t, dir, testkit.RenderProjectRequest{
		Config: project.Config{
			ProjectName:  "Portable",
			GoModuleName: "example.com/portable",
			Render:       project.RenderConfig{Components: project.Components{CLI: true, WebAPI: true}},
		},
	})
	bin := testkit.EnsureIntegrationForjBinary(t)
	env := testkit.IntegrationGoProcessEnv(t, nil)
	render := func() []byte {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), bin, "deploy:render", "--arch", "amd64")
		cmd.Dir, cmd.Env = dir, env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("render: %v\n%s", err, out)
		}
		manifest, err := os.ReadFile(filepath.Join(dir, deploymentDir, "compose.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		return manifest
	}
	first := render()
	if !bytes.Contains(first, []byte("linux/amd64")) || !bytes.Equal(first, render()) {
		t.Fatal("expected stable Linux build contexts")
	}
	files, err := filepath.Glob(filepath.Join(dir, deploymentDir, "image-*", "*"))
	if err != nil || len(files) != 2 || filepath.Base(files[0]) != "Dockerfile" || filepath.Base(files[1]) != "app" {
		t.Fatalf("unexpected build contents %v: %v", files, err)
	}

	// A normal git add must include operator overrides without staging generated destinations.
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return string(out)
	}
	git("init", "-q")
	if err := os.WriteFile(filepath.Join(dir, deploymentDir+".yml"), []byte(deploymentHeader), 0600); err != nil {
		t.Fatal(err)
	}
	if got := git("ls-files", "--others", "--exclude-standard", "deploy"); got != "" {
		t.Fatalf("unexpected generated files in Git: %s", got)
	}
	if err := os.WriteFile(filepath.Join(dir, deploymentDir, "compose.override.yaml"), []byte("services: {}"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := git("ls-files", "--others", "--exclude-standard", "deploy"); got != "deploy/production/compose.override.yaml\n" {
		t.Fatalf("missing operator override: %s", got)
	}
}
