package forj

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/goforj/goforj/project"
)

// TestDemoMigrationsRenderToTopLevelMigrations keeps demo migrations in the project-owned migration directory.
func TestDemoMigrationsRenderToTopLevelMigrations(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	t.Cleanup(func() {
		_ = os.Chdir(wd)
	})

	tmp := t.TempDir()
	if err := os.Chdir(tmp); err != nil {
		t.Fatalf("chdir: %v", err)
	}

	renderer := unitProjectRenderer(t)
	renderer.config = &project.Config{
		ProjectName:  "DemoApp",
		GoModuleName: "example.com/demoapp",
		Render: project.RenderConfig{
			Components: project.Components{
				DemoApp:        true,
				Jobs:           true,
				DatabaseSQLite: true,
			},
		},
	}
	initializeDefaultResourceStateForTest(t, renderer)

	if err := renderer.seedTypedMigrations("migrations/builtin/2026_02_11_000012_monitor_alert_policy_columns.go"); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join("migrations", "2026_02_11_000012_monitor_alert_policy_columns.go")); err != nil {
		t.Fatalf("expected top-level migration: %v", err)
	}
	if _, err := os.Stat(filepath.Join("internal", "migrations", "2026_02_11_000012_monitor_alert_policy_columns.go")); !os.IsNotExist(err) {
		t.Fatalf("expected no internal demo migration file, got err=%v", err)
	}
}

// TestSeedTypedMigrationsPreservesAppSources protects migration history when an existing Project rerenders.
func TestSeedTypedMigrationsPreservesAppSources(t *testing.T) {
	t.Chdir(t.TempDir())
	renderer := unitProjectRenderer(t)
	renderer.config = &project.Config{GoModuleName: "example.com/project"}
	const root = "migrations/"
	const sessions = "2026_04_09_000002_auth_sessions"
	const users = "2026_04_09_000001_auth_users"
	const resets = "2026_04_09_000003_auth_password_resets"
	if err := os.MkdirAll(root+"app/default", 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{sessions + ".go", "app/default/" + users + ".go"} {
		if err := os.WriteFile(root+name, []byte("app-owned"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		if err := renderer.seedTypedMigrations("migrations/builtin/"+sessions+".go", "migrations/builtin/"+users+".go", "migrations/builtin/"+resets+".go"); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{users} {
		if _, err := os.Stat(root + name + ".go"); !os.IsNotExist(err) {
			t.Fatalf("duplicate %s: %v", name, err)
		}
	}
	for _, name := range []string{sessions + ".go", "app/default/" + users + ".go"} {
		if data, err := os.ReadFile(root + name); err != nil || string(data) != "app-owned" {
			t.Fatalf("%s changed: %q, %v", name, data, err)
		}
	}
	if data, err := os.ReadFile(root + resets + ".go"); err != nil || !strings.Contains(string(data), "type CreateAuthPasswordResets struct") {
		t.Fatalf("missing stock migration: %v", err)
	}
}
