//go:build integration

package deploy

import (
	"bytes"
	"debug/buildinfo"
	"debug/elf"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"goforj.dev/internal/testkit"
	"goforj.dev/project"
	"gopkg.in/yaml.v3"
)

// TestMain releases the CLI binary and tools shared by deployment integration tests.
func TestMain(m *testing.M) {
	code := m.Run()
	testkit.CleanupIntegrationHarness()
	os.Exit(code)
}

// TestDeploymentRenderTemplCrossCompilation checks host execution of templ and Linux packaging together.
func TestDeploymentRenderTemplCrossCompilation(t *testing.T) {
	dir := t.TempDir()
	testkit.RenderProjectWithForj(t, dir, testkit.RenderProjectRequest{
		Config: project.Config{
			ProjectName:  "TemplPortable",
			GoModuleName: "example.com/templportable",
			Render: project.RenderConfig{
				GoForjVersion: "fixture-version",
				StarterKit:    project.StarterKitTemplHTMX,
				Components:    project.Components{CLI: true, WebAPI: true, WebUI: true},
			},
		},
	})
	arch, machine := "amd64", elf.EM_X86_64
	if runtime.GOARCH == "amd64" {
		arch, machine = "arm64", elf.EM_AARCH64
	}
	cmd := exec.CommandContext(t.Context(), testkit.EnsureIntegrationForjBinary(t), "deploy:render", "--arch", arch)
	cmd.Dir, cmd.Env = dir, testkit.IntegrationGoProcessEnv(t, nil)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("render templ deployment for linux/%s: %v\n%s", arch, err, out)
	}
	files, err := filepath.Glob(filepath.Join(dir, deploymentDir, "image-*", "app"))
	if err != nil || len(files) != 1 {
		t.Fatalf("expected one packaged App, got %v: %v", files, err)
	}
	binary, err := elf.Open(files[0])
	if err != nil {
		t.Fatalf("packaged App is not ELF: %v", err)
	}
	defer binary.Close()
	if binary.Machine != machine {
		t.Fatalf("packaged App targets %s, expected %s", binary.Machine, machine)
	}
	t.Logf("packaged linux/%s ELF (%s) on %s/%s", arch, binary.Machine, runtime.GOOS, runtime.GOARCH)
}

// TestDeploymentRenderFromSource exercises Linux packaging without requiring Docker in CI.
func TestDeploymentRenderFromSource(t *testing.T) {
	dir := t.TempDir()
	testkit.RenderProjectWithForj(t, dir, testkit.RenderProjectRequest{
		Config: project.Config{
			ProjectName:  "Portable",
			GoModuleName: "example.com/portable",
			Render:       project.RenderConfig{GoForjVersion: "fixture-version", Components: project.Components{CLI: true, WebAPI: true}},
		},
	})
	bin := testkit.EnsureIntegrationForjBinary(t)
	env := testkit.IntegrationGoProcessEnv(t, nil)
	preview := exec.CommandContext(t.Context(), bin, "deploy", "--dry-run", "--json", "--host", "ops@preview.invalid", "--provision")
	preview.Dir, preview.Env = dir, env
	out, err := preview.CombinedOutput()
	var report deploymentPreview
	if err != nil || json.Unmarshal(out, &report) != nil || !report.DryRun || report.Project != "portable-production" || report.Apps["app"].HTTP != "loopback" {
		t.Fatalf("preview: %v\n%s", err, out)
	}
	for _, path := range []string{deploymentDir, deploymentDir + ".yml", "_data/forj/production.lock", "_data/forj/production-releases.json", "deploy.yaml"} {
		if _, err := os.Stat(filepath.Join(dir, path)); !os.IsNotExist(err) {
			t.Fatalf("preview created %s: %v", path, err)
		}
	}
	render := func(t *testing.T) []byte {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), bin, "deploy:render", "--arch", "amd64")
		cmd.Dir, cmd.Env = dir, env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("render: %v\n%s", err, out)
		} else if !bytes.Contains(out, []byte("In the copied directory, run forj deploy")) || bytes.Contains(out, []byte("docker compose up")) {
			t.Fatalf("render should recommend the checked startup path: %s", out)
		}
		manifest, err := os.ReadFile(filepath.Join(dir, deploymentDir, "compose.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		return manifest
	}
	first := render(t)
	if !bytes.Contains(first, []byte("name: "+report.Project)) || !bytes.Contains(first, []byte("linux/amd64")) {
		t.Fatal("expected a Linux build for the previewed Project")
	}
	files, err := filepath.Glob(filepath.Join(dir, deploymentDir, "image-*", "*"))
	if err != nil || len(files) != 2 || filepath.Base(files[0]) != "Dockerfile" || filepath.Base(files[1]) != "app" {
		t.Fatalf("unexpected build contents %v: %v", files, err)
	}
	if err := os.Remove(files[1]); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, render(t)) {
		t.Fatal("repairing a missing executable changed the Compose manifest")
	}
	if info, err := os.Stat(files[1]); err != nil || info.Size() == 0 {
		t.Fatalf("render reported success without restoring the executable: %v", err)
	}
	dockerfile, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	// Applying permissions after the final COPY stores the whole App twice.
	_, runtime, found := bytes.Cut(dockerfile, []byte("\nFROM runtime\n"))
	if !found || !bytes.Contains(runtime, []byte("COPY --from=executable /app /app")) ||
		bytes.Contains(runtime, []byte("chmod")) || !bytes.Contains(runtime, []byte("USER 65532:65532")) {
		t.Fatalf("expected one non-root App layer in the runtime image:\n%s", dockerfile)
	}
	testPackagedAbout(t, dir)

	// A fresh teammate needs shared bindings and examples without staging private bundles.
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
	for _, name := range []string{"deploy.yaml", "deploy/production/compose.override.yaml", "deploy/stage-east/.env", "deploy/stage-east/.env.local", "deploy/stage-east/.env.example"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte("example"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	want := "deploy.yaml\ndeploy/production.yml\ndeploy/production/.env.example\ndeploy/production/compose.override.yaml\ndeploy/stage-east/.env.example\n"
	if got := git("ls-files", "--others", "--exclude-standard", "deploy", "deploy.yaml"); got != want {
		t.Fatalf("unexpected shared deployment files in Git: %s", got)
	}

	t.Run("AppsNamedAfterCommands", func(t *testing.T) {
		for _, name := range []string{"deploy", "use"} {
			add := exec.CommandContext(t.Context(), bin, "make:app", name, "--components", "cli,web-api")
			add.Dir, add.Env = dir, env
			if out, err := add.CombinedOutput(); err != nil {
				t.Fatalf("create %s App: %v\n%s", name, err, out)
			}
		}
		var manifest releaseManifest
		if err := yaml.Unmarshal(render(t), &manifest); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"app", "deploy", "use"} {
			binary := filepath.Join(dir, deploymentDir, manifest.Services[name].Build, "app")
			info, err := buildinfo.ReadFile(binary)
			if err != nil {
				t.Fatal(err)
			}
			if info.Path != "example.com/portable/cmd/"+name {
				t.Errorf("%s packaged %s", name, info.Path)
			}
		}
	})
}

// testPackagedAbout exercises the generated binary outside its checkout, as it runs in a deployment.
func testPackagedAbout(t *testing.T, root string) {
	t.Helper()
	dir := t.TempDir()
	app := filepath.Join(dir, "app")
	env := testkit.IntegrationGoProcessEnv(t, map[string]string{"APP_ENV": "production", "NO_COLOR": "1"})
	build := exec.CommandContext(t.Context(), "go", "build", "-o", app, "./cmd/app")
	build.Dir, build.Env = root, env
	if raw, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build local App: %v\n%s", err, raw)
	}
	cfg, err := project.LoadProjectConfigAt(root)
	if err != nil {
		t.Fatal(err)
	}
	about := exec.CommandContext(t.Context(), app, "about")
	about.Dir, about.Env = dir, env
	raw, err := about.Output()
	if err != nil || cfg.Render.GoForjVersion == "" || !bytes.Contains(raw, []byte(cfg.Render.GoForjVersion)) ||
		bytes.Contains(raw, []byte("Wire Generated")) || bytes.Contains(raw, []byte("\x1b[")) {
		t.Fatalf("packaged about: %v\n%s", err, raw)
	}
	local := exec.CommandContext(t.Context(), app, "about")
	local.Dir, local.Env = root, env
	if raw, err := local.Output(); err != nil || !bytes.Contains(raw, []byte("Wire Generated")) {
		t.Fatalf("source about: %v\n%s", err, raw)
	}
}
