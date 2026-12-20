//go:build integration

package forj

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"goforj.dev/internal/testkit"
	"goforj.dev/project"
)

// TestLighthouseUIBundleIntegration verifies stock and Project-owned bundles in a full rendered composition.
func TestLighthouseUIBundleIntegration(t *testing.T) {
	root := t.TempDir()
	env := fixtureBuildEnv()
	request := testkit.RenderProjectRequest{EnvOverrides: env, Config: project.Config{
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
		cmd.Env = testkit.WithEnvOverrides(testkit.BuildEnv(), env)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go %v: %v\n%s", args, err, out)
		}
	}
	render()
	assertProjectRendererTestFileMissing(t, filepath.Join(root, "internal/lighthouse"))
	runGo("build", "./...")
	runGo("test", "-count=1", "./internal/inspects", "-run", "^TestRecordQueryEventNormalizesInspectEvent$")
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

// TestLighthouseComponentIsolationIntegration compiles each process and checks the framework packages it links.
func TestLighthouseComponentIsolationIntegration(t *testing.T) {
	const prefix = "goforj.dev/lighthouse"
	for _, tc := range []struct {
		name       string
		components project.Components
		want, omit []string
	}{
		{"cli", project.Components{CLI: true}, nil, []string{"", "ui"}},
		{"http-storage", project.Components{CLI: true, WebAPI: true, Storage: true}, []string{"", "/storageview"}, []string{"/benchmark", "/cacheview", "/queueview"}},
		{"jobs", project.Components{CLI: true, Jobs: true}, []string{"/benchmark/queuebench", "/queueview"}, []string{"/benchmark/cachebench", "/benchmark/dbbench", "/benchmark/storagebench", "/scheduleview"}},
		{"scheduler", project.Components{CLI: true, Scheduler: true}, []string{"/scheduleview"}, []string{"/benchmark", "/queueview", "/storageview"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			testkit.RenderProjectWithForj(t, root, testkit.RenderProjectRequest{Config: project.Config{
				ProjectName: "Component isolation", GoModuleName: "example.com/isolation", Render: project.RenderConfig{Components: tc.components},
			}})
			assertProjectRendererTestFileMissing(t, filepath.Join(root, "internal/lighthouse"))
			cmd := exec.CommandContext(t.Context(), "go", "list", "-deps", "-export", "./cmd/app")
			cmd.Dir = root
			cmd.Env = testkit.BuildEnv()
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("go list: %v\n%s", err, out)
			}
			deps := strings.Fields(string(out))
			for _, pkg := range tc.want {
				if !slices.Contains(deps, prefix+pkg) {
					t.Errorf("missing package %s%s", prefix, pkg)
				}
			}
			for _, pkg := range tc.omit {
				if slices.Contains(deps, prefix+pkg) {
					t.Errorf("unexpected package %s%s", prefix, pkg)
				}
			}
		})
	}
}

// TestLighthouseMixedCLIIsolationIntegration checks the CLI binary when another App uses Lighthouse.
func TestLighthouseMixedCLIIsolationIntegration(t *testing.T) {
	root := t.TempDir()
	testkit.RenderProjectWithForj(t, root, testkit.RenderProjectRequest{Config: project.Config{
		ProjectName: "Mixed Lighthouse", GoModuleName: "example.com/mixed",
		Render: project.RenderConfig{Components: project.Components{CLI: true, WebAPI: true, Jobs: true, Scheduler: true}},
		Apps:   map[string]project.AppConfig{"tool": {Components: project.Components{CLI: true}}},
	}})
	binary := filepath.Join(t.TempDir(), "tool")
	for _, args := range [][]string{{"build", "-o", binary, "./cmd/tool"}, {"list", "-deps", "./cmd/tool"}} {
		cmd := exec.CommandContext(t.Context(), "go", args...)
		cmd.Dir = root
		cmd.Env = testkit.BuildEnv()
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go %s: %v\n%s", args[0], err, out)
		}
		if args[0] == "list" {
			for _, pkg := range strings.Fields(string(out)) {
				if pkg == "goforj.dev/lighthouse" || pkg == "goforj.dev/lighthouseui" {
					t.Fatalf("CLI-only App depends on %s", pkg)
				}
			}
		}
	}
}

// TestLighthouseCombinedInspectRoutingIntegration exercises the record adapter selected by a full runtime composition.
func TestLighthouseCombinedInspectRoutingIntegration(t *testing.T) {
	root := t.TempDir()
	testkit.RenderProjectWithForj(t, root, testkit.RenderProjectRequest{Config: project.Config{
		ProjectName: "Combined inspects", GoModuleName: "example.com/combined",
		Render: project.RenderConfig{Components: project.Components{CLI: true, WebAPI: true, Jobs: true, Scheduler: true}},
	}})
	fixture, err := os.ReadFile("testdata/lighthouse/combined_inspects_test.go")
	if err != nil {
		t.Fatal(err)
	}
	writeProjectRendererTestFile(t, filepath.Join(root, "internal/inspects/combined_inspects_test.go"), string(fixture))
	cmd := exec.CommandContext(t.Context(), "go", "test", "./internal/inspects", "-run", "^Test(CombinedInspectRouting|RuntimeInspectReconnect)$", "-count=1")
	cmd.Dir = root
	cmd.Env = testkit.BuildEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("combined runtime: %v\n%s", err, out)
	}
}
