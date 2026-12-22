package forj

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"goforj.dev/internal/forj/makeapp"
	"goforj.dev/internal/logger"
	"goforj.dev/internal/projectupgrade"
	"goforj.dev/project"
)

// TestRenderRejectsLauncherConflict verifies the plan and render agree without touching the Project.
func TestRenderRejectsLauncherConflict(t *testing.T) {
	for _, app := range []string{"app", "configured", "composed"} {
		t.Run(app, func(t *testing.T) {
			root := frameworkUpgradeFixture(t, true)
			t.Chdir(root)
			if app == "configured" {
				config, err := os.ReadFile(".goforj.yml")
				if err != nil {
					t.Fatal(err)
				}
				writeProjectRendererTestFile(t, ".goforj.yml", string(config)+"\napps:\n  configured:\n    components: [cli]\n")
			}
			if app == "composed" {
				writeProjectRendererTestFile(t, "app/composed/commands.go", "package composedapp\n")
			}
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
			if app != project.DefaultAppName {
				_, err := NewProjectRenderer(log).RemoveApp(project.AppForName(app))
				if err == nil || !strings.Contains(err.Error(), path) {
					t.Fatalf("expected removal to reject %s, got %v", path, err)
				}
			}
			if !reflect.DeepEqual(before, openAPIUpgradeSnapshot(t, root)) {
				t.Fatal("inspection, render, or removal modified the Project")
			}
		})
	}
}

// TestExampleRenderPlanReportsLauncherConflict verifies implicit example Apps use the same inventory in plan and render.
func TestExampleRenderPlanReportsLauncherConflict(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	writeProjectRendererTestFile(t, ".goforj.yml", "project_name: Example\nmodule_name: example.com/eats\nrender:\n  example: gopher_eats\n  components: [cli]\n")
	const path = "cmd/kitchen/main.go"
	writeProjectRendererTestFile(t, filepath.FromSlash(path), "package main\nfunc main() { println(\"custom kitchen command\") }\n")
	before := openAPIUpgradeSnapshot(t, root)

	snapshot, err := frameworkUpgradeSnapshot(root)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := projectupgrade.Build(root, snapshot, nil)
	if err != nil {
		t.Fatal(err)
	}
	assertLauncherPlanAction(t, plan, path, "resolve-launcher-conflict-before-render")
	assertLauncherPlanAction(t, plan, "cmd/delivery/main.go", "review-missing")

	if err := unitProjectRenderer(t).Render(ComponentRenderInput{renderAll: true}); err == nil || !strings.Contains(filepath.ToSlash(err.Error()), path) {
		t.Fatalf("expected render to reject %s, got %v", path, err)
	}
	if !reflect.DeepEqual(before, openAPIUpgradeSnapshot(t, root)) {
		t.Fatal("inspection or rejected render modified the Project")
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

// TestStandaloneCommandIsOutsideAppOwnership keeps standalone commands out of plans, rendering, and removal.
func TestStandaloneCommandIsOutsideAppOwnership(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	intent := &frameworkRenderIntent{Config: &project.Config{
		ProjectName:  "Standalone command",
		GoModuleName: "example.com/standalone",
		Render:       project.RenderConfig{Components: project.Components{CLI: true}},
	}}
	if err := writeFrameworkProjection(root, intent); err != nil {
		t.Fatal(err)
	}
	const path = "cmd/upgradeprobe/main.go"
	const source = "package main\nfunc main() { println(\"standalone\") }\n"
	writeProjectRendererTestFile(t, filepath.FromSlash(path), source)
	before := openAPIUpgradeSnapshot(t, root)
	plan := RenderCmd{Plan: true}
	var output bytes.Buffer
	if err := plan.runFrameworkUpgradeInspection(&output); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), path) {
		t.Fatalf("plan treated %s as an App launcher", path)
	}
	renderer := unitProjectRenderer(t)
	result, err := renderer.RemoveApp(project.AppForName("upgradeprobe"))
	if err != nil || result.Changed() {
		t.Fatalf("remove returned %v, %v for a standalone command", result, err)
	}
	if !reflect.DeepEqual(before, openAPIUpgradeSnapshot(t, root)) {
		t.Fatal("inspection or removal modified the Project")
	}
	if err := renderer.Render(ComponentRenderInput{renderAll: true}); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(filepath.FromSlash(path))
	if err != nil || string(after) != source {
		t.Fatalf("standalone command changed: %v", err)
	}
	if _, err := os.Stat("app/upgradeprobe"); !os.IsNotExist(err) {
		t.Fatalf("standalone command acquired App composition: %v", err)
	}
}

// TestMakerGroupPreflight verifies that both render paths reject an occupied maker registry before changing the Project.
func TestMakerGroupPreflight(t *testing.T) {
	for _, name := range []string{"app", "billing"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			writeProjectRendererTestFile(t, ".goforj.yml", "project_name: Store\nmodule_name: example.com/store\nrender:\n  components: [cli]\n")
			app := project.AppForName(name)
			if name != "app" {
				writeProjectRendererTestFile(t, filepath.Join(app.AppDir, "commands.go"), "package billingapp\n")
			}
			path := filepath.Join(app.AppDir, "make_commands.go")
			writeProjectRendererTestFile(t, path, "package app\nconst StoreTaskPrefix = \"store\"\n")
			before := openAPIUpgradeSnapshot(t, root)

			target, err := frameworkUpgradeSnapshot(root)
			if err != nil {
				t.Fatal(err)
			}
			plan, err := projectupgrade.Build(root, target, nil)
			if err != nil {
				t.Fatal(err)
			}
			assertLauncherPlanAction(t, plan, filepath.ToSlash(path), "resolve-maker-group-conflict-before-render")
			renderer := unitProjectRenderer(t)
			for _, err := range []error{
				renderer.Render(ComponentRenderInput{renderAll: true}),
				renderer.RenderAppOnly(app, makeapp.RenderOptions{SkipWire: true}),
			} {
				if err == nil || !strings.Contains(filepath.ToSlash(err.Error()), filepath.ToSlash(path)) {
					t.Fatalf("expected the collision at %s, got %v", path, err)
				}
			}
			if !reflect.DeepEqual(before, openAPIUpgradeSnapshot(t, root)) {
				t.Fatal("rejected maker registry collision changed the Project")
			}
		})
	}
}

// TestMakerGroupRejectsLinkedFile prevents the registry writer from following a link to unrelated generated source.
func TestMakerGroupRejectsLinkedFile(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const path = "make_commands.go"
	if err := root.Symlink("missing.go", path); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := validateMakerGroupDestination(root, path); err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("accepted linked destination: %v", err)
	}
}

// TestAppRBACDatabase prevents a sibling App's database from masking a missing worker dependency.
func TestAppRBACDatabase(t *testing.T) {
	t.Chdir(t.TempDir())
	config := &project.Config{
		Render: project.RenderConfig{Components: project.Components{CLI: true}},
		Apps: map[string]project.AppConfig{
			"reports": {Components: project.Components{DatabaseSQLite: true}},
			"worker":  {Components: project.Components{RBAC: true}},
		},
	}
	renderer := projectRendererForTest(t, config)
	apps := renderer.workspace.runtimeApps(config)
	if err := renderer.validateAppComposition(apps); err == nil || !strings.Contains(err.Error(), "worker") || !strings.Contains(err.Error(), "rbac component requires a database. Add database_sqlite, database_mysql or database_postgres") {
		t.Fatalf("worker without a database: %v", err)
	}
	config.Render.Components.DatabaseSQLite = true
	if err := renderer.validateAppComposition(apps); err != nil {
		t.Fatalf("worker with shared database: %v", err)
	}
}
