//go:build integration && multiapp

package forj

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"database/sql"
	"goforj.dev/internal/testkit"
	"goforj.dev/project"
	"goforj.dev/sqlite"
)

// TestMakeAppMultiAppRuntimeSmoke proves make:app-created apps can run together without port conflicts.
func TestMakeAppMultiAppRuntimeSmoke(t *testing.T) {
	requirePortsAvailable(t, []string{
		"127.0.0.1:3000",
		"127.0.0.1:3001",
		"127.0.0.1:3002",
		"127.0.0.1:10000",
		"127.0.0.1:10001",
		"127.0.0.1:10002",
		"127.0.0.1:10010",
		"127.0.0.1:10011",
		"127.0.0.1:10012",
		"127.0.0.1:10020",
		"127.0.0.1:10021",
		"127.0.0.1:10022",
	})

	projectDir := t.TempDir()
	renderMakeAppSmokeProject(t, projectDir)
	runMakeAppSmokeForj(t, projectDir, "make:app", "billing", "--components", "web-api,scheduler,jobs")
	runMakeAppSmokeForj(t, projectDir, "make:app", "reporting", "--components", "web-api,scheduler,jobs")
	buildMultiAppRuntimeBinaries(t, projectDir, []multiAppRuntimeSpec{
		{name: "app", packagePath: "./cmd/app"},
		{name: "billing", packagePath: "./cmd/billing"},
		{name: "reporting", packagePath: "./cmd/reporting"},
	})

	apps := []multiAppRuntimeSpec{
		{name: "app", httpPort: "3000", metricsPort: "10000", schedulerMetricsPort: "10001", workerMetricsPort: "10002"},
		{name: "billing", httpPort: "3001", metricsPort: "10010", schedulerMetricsPort: "10011", workerMetricsPort: "10012"},
		{name: "reporting", httpPort: "3002", metricsPort: "10020", schedulerMetricsPort: "10021", workerMetricsPort: "10022"},
	}
	procs := make([]*procHandle, 0, len(apps))
	for _, app := range apps {
		procs = append(procs, startAppHTTPRuntime(t, projectDir, app))
		procs = append(procs, startAppSchedulerRuntime(t, projectDir, app))
		procs = append(procs, startAppWorkerRuntime(t, projectDir, app))
	}
	defer stopMakeAppSmokeRuntimes(t, procs)

	checks := make([]runtimeReadinessCheck, 0, len(apps)*3)
	for _, app := range apps {
		app := app
		httpProc := findRuntimeProc(t, procs, app.name+" http")
		schedulerProc := findRuntimeProc(t, procs, app.name+" scheduler")
		workerProc := findRuntimeProc(t, procs, app.name+" worker")
		checks = append(checks,
			runtimeReadinessCheck{
				name: app.name + " http",
				run: func() error {
					return assertAppHTTPRuntimeReady(app, httpProc)
				},
			},
			runtimeReadinessCheck{
				name: app.name + " scheduler metrics",
				run: func() error {
					return assertAppMetricsRuntimeReady(app.name+" scheduler", app.schedulerMetricsPort, schedulerProc)
				},
			},
			runtimeReadinessCheck{
				name: app.name + " worker metrics",
				run: func() error {
					return assertAppMetricsRuntimeReady(app.name+" worker", app.workerMetricsPort, workerProc)
				},
			},
		)
	}
	assertRuntimeReadiness(t, checks)
}

// TestMakeAppMultiAppSQLiteMigrationsSmoke proves make:app-created apps own independent SQLite migration streams.
func TestMakeAppMultiAppSQLiteMigrationsSmoke(t *testing.T) {
	projectDir := t.TempDir()
	renderMakeAppMigrationSmokeProject(t, projectDir)
	writeTypedSmokeMigration(t, projectDir, "app", "app_widgets")
	runMakeAppSmokeForj(t, projectDir, "make:app", "billing", "--components", "web-api,database-sqlite")
	runMakeAppSmokeForj(t, projectDir, "make:app", "reporting", "--components", "web-api,database-sqlite")
	writeTypedSmokeMigration(t, projectDir, "billing", "billing_widgets")
	writeTypedSmokeMigration(t, projectDir, "reporting", "reporting_widgets")
	// A file added by hand to an existing stream must run on the very next Go build.
	const source = `package migrations
import "goforj.dev/schema"
// init includes the migration in the billing stream.
func init() { Migrations.Add(AddBillingNotes{}) }
// AddBillingNotes extends the billing fixture without invoking the maker.
type AddBillingNotes struct{}
// Up creates the notes table for this App.
func (AddBillingNotes) Up(s *schema.Editor) { s.CreateTable("billing_notes", schema.ID("id")) }
// Down removes the notes table.
func (AddBillingNotes) Down(s *schema.Editor) { s.DropTable("billing_notes") }
`
	if err := os.WriteFile(filepath.Join(projectDir, "migrations/billing/default/2026_01_01_000000_add_billing_notes.go"), []byte(source), 0644); err != nil {
		t.Fatal(err)
	}
	buildMultiAppRuntimeBinaries(t, projectDir, []multiAppRuntimeSpec{
		{name: "app", packagePath: "./cmd/app"},
		{name: "billing", packagePath: "./cmd/billing"},
		{name: "reporting", packagePath: "./cmd/reporting"},
	})

	if err := os.Rename(filepath.Join(projectDir, "migrations"), filepath.Join(t.TempDir(), "sources")); err != nil {
		t.Fatal(err)
	}

	runMakeAppSmokeBinary(t, projectDir, "app", "migrate")
	runMakeAppSmokeBinary(t, projectDir, "billing", "migrate")
	runMakeAppSmokeBinary(t, projectDir, "reporting", "migrate")

	assertMakeAppSmokeSQLiteTables(t, filepath.Join(projectDir, "_data", "sqlite", "app.db"), []string{"app_widgets"}, []string{"billing_widgets", "reporting_widgets", "billing_notes"})
	assertMakeAppSmokeSQLiteTables(t, filepath.Join(projectDir, "_data", "sqlite", "billing.db"), []string{"billing_widgets", "billing_notes"}, []string{"app_widgets", "reporting_widgets"})
	assertMakeAppSmokeSQLiteTables(t, filepath.Join(projectDir, "_data", "sqlite", "reporting.db"), []string{"reporting_widgets"}, []string{"app_widgets", "billing_widgets", "billing_notes"})
}

// TestNamedAppRoleMigrations proves the first role store can live outside the default App.
func TestNamedAppRoleMigrations(t *testing.T) {
	dir := t.TempDir()
	testkit.RenderProjectWithForj(t, dir, testkit.RenderProjectRequest{
		Config: project.Config{
			ProjectName:  "RoleEditors",
			GoModuleName: "example.com/editors",
			Render:       project.RenderConfig{Components: project.Components{CLI: true}},
		},
	})
	tables := []string{"authz_revisions", "authz_roles", "authz_permissions", "authz_subject_roles", "authz_role_permissions", "authz_role_inheritance", "authz_audit_log"}
	runMakeAppSmokeForj(t, dir, "make:app", "backoffice", "--components", "rbac,database-sqlite")
	runMakeAppSmokeForj(t, dir, "backoffice", "migrate")
	assertMakeAppSmokeSQLiteTables(t, filepath.Join(dir, "_data", "sqlite", "backoffice.db"), tables, nil)

	// Adding an earlier App must not register the same schema twice on a shared database.
	runMakeAppSmokeForj(t, dir, "make:app", "admin", "--components", "rbac,database-sqlite")
	runMakeAppSmokeForj(t, dir, "render")
	files, err := filepath.Glob(filepath.Join(dir, "migrations", "*", "default", "*_authorization.go"))
	if err != nil || len(files) != 1 || filepath.Dir(files[0]) != filepath.Join(dir, "migrations", "backoffice", "default") {
		t.Fatalf("role migration changed streams: %v, %v", files, err)
	}
	// A second independent database opts in by reusing the Project's migration source.
	data, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "migrations", "admin", "default")
	if err := os.MkdirAll(other, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, filepath.Base(files[0])), data, 0644); err != nil {
		t.Fatal(err)
	}
	runMakeAppSmokeForj(t, dir, "render")
	runMakeAppSmokeForj(t, dir, "admin", "migrate")
	assertMakeAppSmokeSQLiteTables(t, filepath.Join(dir, "_data", "sqlite", "admin.db"), tables, nil)
	if out := runMakeAppSmokeForj(t, dir, "backoffice", "migrate"); !strings.Contains(out, "migrations complete (0)") {
		t.Fatalf("unexpected pending migration in backoffice: %s", out)
	}
}

// renderMakeAppSmokeProject keeps the fixture dependency-light so CI can prove multi-app behavior without Docker.
func renderMakeAppSmokeProject(t *testing.T, dir string) {
	t.Helper()
	testkit.RenderProjectWithForj(t, dir, testkit.RenderProjectRequest{
		Config: project.Config{
			ProjectName:  "MakeAppSmoke",
			GoModuleName: "example.com/makeappsmoke",
			UpdatedAt:    "2026-06-10 00:00:00 UTC",
			Render: project.RenderConfig{
				Components: project.Components{
					CLI:       true,
					WebAPI:    true,
					Metrics:   true,
					Scheduler: true,
					Jobs:      true,
				},
			},
		},
	})
	if err := testkit.ReplaceOrAppendEnvValues([]string{filepath.Join(dir, ".env")}, map[string]string{
		"QUEUE_DRIVER":            "workerpool",
		"QUEUE_SUPPORTED_DRIVERS": "workerpool",
	}); err != nil {
		t.Fatalf("persist workerpool queue selection: %v", err)
	}
	runMakeAppSmokeForj(t, dir, "generate", "--queue")
}

// renderMakeAppMigrationSmokeProject enables SQLite so app migrations can run without external services.
func renderMakeAppMigrationSmokeProject(t *testing.T, dir string) {
	t.Helper()
	testkit.RenderProjectWithForj(t, dir, testkit.RenderProjectRequest{
		Config: project.Config{
			ProjectName:  "MakeAppMigrationSmoke",
			GoModuleName: "example.com/makeappmigrationsmoke",
			UpdatedAt:    "2026-06-10 00:00:00 UTC",
			Render: project.RenderConfig{
				Components: project.Components{
					CLI:            true,
					WebAPI:         true,
					DatabaseSQLite: true,
				},
			},
		},
	})
}

// runMakeAppSmokeForj uses the real CLI binary so the smoke test covers the public make:app path.
func runMakeAppSmokeForj(t *testing.T, projectDir string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, testkit.EnsureIntegrationForjBinary(t), args...)
	cmd.Dir = projectDir
	cmd.Env = testkit.IntegrationGoProcessEnv(t, nil)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("forj %s failed: %v\n%s", strings.Join(args, " "), err, out.String())
	}
	return out.String()
}

// runMakeAppSmokeBinary exercises generated app binaries instead of renderer internals.
func runMakeAppSmokeBinary(t *testing.T, projectDir string, appName string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(projectDir, "bin", appName), args...)
	cmd.Dir = projectDir
	cmd.Env = testkit.IntegrationProcessEnv(t, nil)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("%s %s failed: %v\n%s", appName, strings.Join(args, " "), err, out.String())
	}
	return out.String()
}

// writeTypedSmokeMigration edits a scaffold through the same files an App owner uses.
func writeTypedSmokeMigration(t *testing.T, root, app, table string) {
	t.Helper()
	dir := filepath.Join(root, "migrations", app, "default")
	args := []string{"make:migration", "create_widgets", "--no-open"}
	if app != "app" {
		args = append([]string{app}, args...)
	}
	runMakeAppSmokeForj(t, root, args...)
	files, err := filepath.Glob(filepath.Join(dir, "*_create_widgets.go"))
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	source, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	// A sibling helper and embedded file must stay in the same package after make:app.
	if err := os.WriteFile(filepath.Join(dir, "table.txt"), []byte(table), 0644); err != nil {
		t.Fatal(err)
	}
	const helper = "package migrations\nimport _ \"embed\"\n//go:embed table.txt\nvar tableName string\n"
	if err := os.WriteFile(filepath.Join(dir, "table_name.go"), []byte(helper), 0644); err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(source), "Up(s *schema.Editor) {", "Up(s *schema.Editor) {\n\ts.CreateTable(tableName, schema.ID(\"id\"))", 1)
	text = strings.Replace(text, "Down(s *schema.Editor) {", "Down(s *schema.Editor) {\n\ts.DropTable(tableName)", 1)
	if err := os.WriteFile(files[0], []byte(text), 0644); err != nil {
		t.Fatal(err)
	}
}

// assertMakeAppSmokeSQLiteTables verifies each app migrated only its own SQLite database.
func assertMakeAppSmokeSQLiteTables(t *testing.T, dbPath string, present []string, absent []string) {
	t.Helper()
	db, err := sql.Open(sqlite.DriverName, dbPath)
	if err != nil {
		t.Fatalf("open sqlite db %s: %v", dbPath, err)
	}
	t.Cleanup(func() { _ = db.Close() })
	hasTable := func(name string) bool {
		var exists bool
		if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name=?)", name).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		return exists
	}
	for _, table := range present {
		if !hasTable(table) {
			t.Fatalf("expected %s to contain table %s", dbPath, table)
		}
	}
	for _, table := range absent {
		if hasTable(table) {
			t.Fatalf("expected %s not to contain table %s", dbPath, table)
		}
	}
}

// stopMakeAppSmokeRuntimes stops all app processes concurrently to keep failed CI runs short.
func stopMakeAppSmokeRuntimes(t *testing.T, procs []*procHandle) {
	t.Helper()
	done := make(chan struct{}, len(procs))
	for _, proc := range procs {
		proc := proc
		go func() {
			stopProcAsync(t, proc.name, proc, time.Second)
			done <- struct{}{}
		}()
	}
	for range procs {
		<-done
	}
}
