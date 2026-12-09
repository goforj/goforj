//go:build integration

package forj

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"testing"
	"time"

	"github.com/goforj/goforj/internal/testkit"
	"github.com/goforj/goforj/project"
)

// TestLighthouseUIBundleIntegration verifies stock and Project-owned bundles in a full rendered composition.
func TestLighthouseUIBundleIntegration(t *testing.T) {
	root := t.TempDir()
	request := testkit.RenderProjectRequest{Config: project.Config{
		ProjectName: "Lighthouse UI Contract", GoModuleName: "example.com/lighthouse-ui-contract",
		Render: project.RenderConfig{Components: project.Components{
			CLI: true, WebAPI: true, WebUI: true, Auth: true, OAuth: true,
			Metrics: true, Observability: true, Grafana: true, Docker: true,
			DatabaseSQLite: true, Cache: true, Storage: true, Events: true,
			Jobs: true, Scheduler: true, Mail: true, Feature: true, Notification: true, Search: true,
		}},
	}}
	render := func() { t.Helper(); testkit.RenderProjectWithForj(t, root, request) }
	runGo := func(args ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "go", args...)
		cmd.Dir = root
		cmd.Env = testkit.BuildEnv()
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go %v: %v\n%s", args, err, out)
		}
	}
	render()
	assertProjectRendererTestFileMissing(t, filepath.Join(root, "internal/lighthouse"))
	runGo("build", "./...")
	bundle := filepath.Join(root, "internal/http/lighthouse-ui")
	const customIndex = `<script src="/lighthouse/assets/owner.js"></script>`
	writeProjectRendererTestFile(t, filepath.Join(bundle, "index.html"), customIndex)
	writeProjectRendererTestFile(t, filepath.Join(bundle, "assets/owner.js"), "window.owner = true")
	render()
	assertProjectRendererTestFileMissing(t, filepath.Join(root, "internal/lighthouse"))
	fixture, err := os.ReadFile("testdata/lighthouse-ui/custom_dashboard_test.go")
	if err != nil {
		t.Fatal(err)
	}
	writeProjectRendererTestFile(t, filepath.Join(root, "internal/http/custom_dashboard_test.go"), string(fixture))
	runGo("test", "./internal/http", "-run", "^TestProjectDashboard$", "-count=1")
}

// TestCLIOnlyProjectOmitsLighthouse keeps the console and dashboard out of a command-only App's build.
func TestCLIOnlyProjectOmitsLighthouse(t *testing.T) {
	root := t.TempDir()
	testkit.RenderProjectWithForj(t, root, testkit.RenderProjectRequest{Config: project.Config{
		ProjectName: "CLI only", GoModuleName: "example.com/cli-only", Render: project.RenderConfig{Components: project.Components{CLI: true}},
	}})
	assertProjectRendererTestFileMissing(t, filepath.Join(root, "internal/lighthouse"))
	cmd := exec.CommandContext(t.Context(), "go", "list", "-deps", "./cmd/app")
	cmd.Dir = root
	cmd.Env = testkit.BuildEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	for dep := range strings.Lines(string(out)) {
		if strings.HasPrefix(dep, "github.com/goforj/goforj/lighthouse") {
			t.Fatalf("CLI-only App links %s", dep)
		}
	}
}
