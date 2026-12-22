package forj

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"goforj.dev/project"
)

// TestDemoMigrationsRenderToDefaultStream keeps demo migrations in the project-owned migration directory.
func TestDemoMigrationsRenderToDefaultStream(t *testing.T) {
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

	if _, err := os.Stat(filepath.Join("migrations", "app", "default", "2026_02_11_000012_monitor_alert_policy_columns.go")); err != nil {
		t.Fatalf("expected default stream migration: %v", err)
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
	const root = "migrations/app/default/"
	const sessions = "2026_04_09_000002_auth_sessions"
	const users = "2026_04_09_000001_auth_users"
	const resets = "2026_04_09_000003_auth_password_resets"
	if err := os.MkdirAll(root, 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{sessions + ".go", users + ".go"} {
		if err := os.WriteFile(root+name, []byte("app-owned"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		if err := renderer.seedTypedMigrations("migrations/builtin/"+sessions+".go", "migrations/builtin/"+users+".go", "migrations/builtin/"+resets+".go"); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{sessions + ".go", users + ".go"} {
		if data, err := os.ReadFile(root + name); err != nil || string(data) != "app-owned" {
			t.Fatalf("%s changed: %q, %v", name, data, err)
		}
	}
	if data, err := os.ReadFile(root + resets + ".go"); err != nil || !strings.Contains(string(data), "type CreateAuthPasswordResets struct") {
		t.Fatalf("missing stock migration: %v", err)
	}
}

// TestSeedRoleMigration keeps one migration even when an owner moves it to a custom connection.
func TestSeedRoleMigration(t *testing.T) {
	t.Chdir(t.TempDir())
	renderer := unitProjectRenderer(t)
	renderer.config = &project.Config{
		GoModuleName: "example.com/editors",
		Render:       project.RenderConfig{Components: project.Components{CLI: true}},
	}
	if err := renderer.seedRoleMigration(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("migrations"); !os.IsNotExist(err) {
		t.Fatalf("unexpected migration directory: %v", err)
	}
	roles := project.Components{CLI: true, RBAC: true, DatabaseSQLite: true}
	renderer.config.Apps = map[string]project.AppConfig{"writer": {Components: roles}, "reader": {Components: roles}}
	initializeDefaultResourceStateForTest(t, renderer)
	if err := renderer.seedRoleMigration(); err != nil {
		t.Fatal(err)
	}
	const name = "2026_12_20_000001_authorization.go"
	original := filepath.Join("migrations", "reader", "default", name)
	owner := filepath.Join("migrations", "reader", "accounts")
	if err := os.MkdirAll(owner, 0755); err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(owner, name)
	if err := os.Rename(original, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(moved, []byte("customized"), 0644); err != nil {
		t.Fatal(err)
	}
	renderer.config.Render.Components = roles
	if err := renderer.seedRoleMigration(); err != nil {
		t.Fatal(err)
	}
	if files, err := filepath.Glob(filepath.Join("migrations", "*", "*", name)); err != nil || len(files) != 1 || files[0] != moved {
		t.Fatalf("migration owners: %v, %v", files, err)
	}
	if data, err := os.ReadFile(moved); err != nil || string(data) != "customized" {
		t.Fatalf("migration edited: %q, %v", data, err)
	}
}
