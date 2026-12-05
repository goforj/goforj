package forj

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/goforj/goforj/internal/logger"
	"github.com/goforj/goforj/internal/projectupgrade"
	"github.com/goforj/goforj/project"
)

// TestRenderRejectsLauncherConflict verifies the plan and render agree without touching the Project.
func TestRenderRejectsLauncherConflict(t *testing.T) {
	for _, app := range []string{"app", "upgradeprobe"} {
		t.Run(app, func(t *testing.T) {
			root := frameworkUpgradeFixture(t, true)
			t.Chdir(root)
			path := "cmd/" + app + "/main.go"
			writeProjectRendererTestFile(t, filepath.Join(root, filepath.FromSlash(path)), "package main\nfunc main() { println(\"custom command\") }\n")
			before := openAPIUpgradeSnapshot(t, root)

			snapshot, err := frameworkUpgradeSnapshot(root)
			if err != nil {
				t.Fatal(err)
			}
			plan := RenderCmd{Plan: true}
			var output bytes.Buffer
			if err := plan.runFrameworkUpgradeInspection(&output); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(output.String(), "\""+path+"\"\tframework-template\tresolve-launcher-conflict-before-render") {
				t.Fatalf("plan did not report the conflict at %s", path)
			}
			baselinePlan, err := projectupgrade.Build(root, snapshot, &snapshot)
			if err != nil {
				t.Fatal(err)
			}
			assertLauncherPlanAction(t, baselinePlan, path, "resolve-launcher-conflict-before-render")

			log := logger.NewSilentLogger()
			render := NewCmd(log, NewProjectRenderer(log))
			if err := render.Run(); err == nil || !strings.Contains(err.Error(), path) {
				t.Fatalf("expected render to reject %s, got %v", path, err)
			}
			if !reflect.DeepEqual(before, openAPIUpgradeSnapshot(t, root)) {
				t.Fatal("inspection or rejected render modified the Project")
			}
		})
	}
}

// TestRenderRefreshesGeneratedLauncher verifies an existing Web UI launcher can become CLI-only.
func TestRenderRefreshesGeneratedLauncher(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	config := &project.Config{ProjectName: "Launcher", GoModuleName: "example.com/launcher", Render: project.RenderConfig{
		Components: project.Components{CLI: true, WebAPI: true, WebUI: true},
	}}
	staging := &frameworkRenderIntent{Config: config}
	webSnapshot, err := frameworkSnapshotForConfig(staging)
	if err != nil {
		t.Fatal(err)
	}

	path := "cmd/app/main.go"
	for _, artifact := range webSnapshot.Artifacts {
		if artifact.Path == path {
			writeProjectRendererTestFile(t, filepath.Join(root, filepath.FromSlash(path)), artifact.Source)
		}
	}

	config.Render.Components = project.Components{CLI: true}
	if err := writeFrameworkProjection(root, staging); err != nil {
		t.Fatal(err)
	}
	cliSnapshot, err := frameworkSnapshotForConfig(staging)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := projectupgrade.Build(root, cliSnapshot, nil)
	if err != nil {
		t.Fatal(err)
	}
	assertLauncherPlanAction(t, plan, path, "refresh-generated-launcher")

	renderer := unitProjectRenderer(t)
	if err := renderer.Render(ComponentRenderInput{renderAll: true}); err != nil {
		t.Fatal(err)
	}
	for _, artifact := range cliSnapshot.Artifacts {
		if artifact.Path == path {
			source, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(source) != artifact.Source {
				t.Fatalf("rendered %s differs from the target launcher", path)
			}
			return
		}
	}
	t.Fatalf("target snapshot lacks %s", path)
}

// assertLauncherPlanAction checks that the plan identifies the launcher and its expected render outcome.
func assertLauncherPlanAction(t *testing.T, plan projectupgrade.Plan, path, action string) {
	t.Helper()
	for _, file := range plan.Files {
		if file.Path == path {
			if file.Action != action {
				t.Fatalf("plan classified %s as %s, want %s", path, file.Action, action)
			}
			return
		}
	}
	t.Fatalf("plan omitted %s", path)
}

// TestRenderRejectsNonRegularLauncher prevents scaffold writes through special launcher paths.
func TestRenderRejectsNonRegularLauncher(t *testing.T) {
	root := frameworkUpgradeFixture(t, true)
	t.Chdir(root)
	path := filepath.Join("cmd", "app", "main.go")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	before := openAPIUpgradeSnapshot(t, root)
	log := logger.NewSilentLogger()
	render := NewCmd(log, NewProjectRenderer(log))
	if err := render.Run(); err == nil || !strings.Contains(err.Error(), path+" must be a regular file") {
		t.Fatalf("expected render to reject %s, got %v", path, err)
	}
	if !reflect.DeepEqual(before, openAPIUpgradeSnapshot(t, root)) {
		t.Fatal("rejected render modified the Project")
	}
}
