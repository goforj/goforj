//go:build integration

package forj

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"goforj.dev/internal/ormtool"
	"goforj.dev/internal/testkit"
	"goforj.dev/project"
)

// TestNativeModelFlow exercises the installed maker, Wire graphs and real transaction boundaries.
func TestNativeModelFlow(t *testing.T) {
	root := t.TempDir()
	repo, err := testkit.RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	testkit.RenderProjectWithForj(t, root, testkit.RenderProjectRequest{
		Config: project.Config{
			ProjectName:  "Native",
			GoModuleName: "example.com/native",
			Render: project.RenderConfig{
				Components: project.Components{CLI: true, WebAPI: true, DatabaseSQLite: true, Metrics: true},
			},
		},
		ModuleReplaces: map[string]string{"goforj.dev": repo},
	})
	schema := seedSQLiteMakeModelTable(t, filepath.Join(root, "_data", "sqlite", "app.db"))
	bin := testkit.EnsureIntegrationForjBinary(t)
	run := func(program string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), program, args...)
		cmd.Dir = root
		cmd.Env = testkit.IntegrationGoProcessEnv(t, map[string]string{"GOWORK": "off"})
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", program, args, err, out)
		}
		return string(out)
	}
	read := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(root, path))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	wire := "app/wire/inject_repositories_app.go"
	before := read(wire)
	args := []string{"make:model", "widgets", "--package", "catalog"}
	preview := run(bin, append(args, "--diff")...)
	if !strings.Contains(preview, "queries_gen.go") {
		t.Fatal(preview)
	}
	if _, err := os.Stat(filepath.Join(root, "internal/catalog")); !os.IsNotExist(err) {
		t.Fatalf("preview touched package: %v", err)
	}
	run(bin, args...)
	path := "internal/catalog/widget.go"
	model := read(path) + `
// Enabled selects widgets available in the catalog.
func (q WidgetQuery) Enabled() WidgetQuery {
	return q.Filter(Widgets().Enabled.Eq(true))
}
`
	writeMakeFlowFile(t, filepath.Join(root, path), model)
	bindings := read("internal/catalog/queries_gen.go")
	run(bin, args...)
	if read(path) != model || read("internal/catalog/queries_gen.go") != bindings || strings.Contains(model, "WidgetRepo") || read(wire) != before {
		t.Fatal("native generation changed user code, bindings or repository wiring")
	}
	// Exercise a migration on an existing model without replacing its query methods.
	if _, err := schema.Exec("ALTER TABLE widgets ADD COLUMN labels TEXT"); err != nil {
		t.Fatal(err)
	}
	model = strings.Replace(model, "package catalog", "package catalog\n\nimport \"goforj.dev/orm\"", 1)
	model = strings.Replace(model, "type Widget struct {", "type Widget struct {\n\tLabels []string", 1)
	model += `
// Fields stores the labels as one JSON array.
func (w Widget) Fields(f orm.Fields) {
	f.Field(w.Labels).JSON()
}
`
	writeMakeFlowFile(t, filepath.Join(root, path), model)
	run(bin, args...)
	if read("internal/catalog/queries_gen.go") == bindings {
		t.Fatal("model storage change did not regenerate bindings")
	}
	controller := "internal/hello/controller.go"
	code := strings.Replace(read(controller), "import (", "import (\n\t\"goforj.dev/orm\"", 1)
	code = strings.Replace(code, "func NewController(", "func NewController(db orm.DB, ", 1)
	writeMakeFlowFile(t, filepath.Join(root, controller), code)
	run(bin, "build")
	if strings.Count(read("app/wire/wire_gen.go"), "database.NewORM(") < 2 {
		t.Fatal("both production and HTTP test graphs must inject the session")
	}
	writeMakeFlowFile(t, filepath.Join(root, "internal/catalog/session_test.go"), nativeSessionTest)
	run("go", "test", "-mod=readonly", "./internal/catalog", "./internal/resources/database")
	if imports := run("go", "list", "-deps", "-test", "./..."); strings.Contains(imports, "gorm.io/") || strings.Contains(imports, "gormbridge") {
		t.Fatal("unexpected legacy ORM in application dependencies")
	}
	t.Run("dev SQL", func(t *testing.T) {
		if _, err := exec.LookPath("sqlc"); err != nil {
			t.Skip("requires sqlc")
		}
		if got := strings.TrimSpace(run("go", "list", "-m", "goforj.dev/orm")); got != "goforj.dev/orm v0.14.1" {
			t.Fatal(got)
		}
		session := t.TempDir()
		t.Setenv(ormtool.SessionEnv, session)
		prepare := func(wantError string) {
			t.Helper()
			cmd := exec.CommandContext(t.Context(), bin, "build")
			cmd.Dir = root
			cmd.Env = testkit.IntegrationGoProcessEnv(t, map[string]string{
				"GOWORK": "off", "FORJ_COMMAND_ORIGIN": "dev_command", "FORJ_DEV_BUILD_PHASE": "prepare",
				ormtool.SessionEnv: session,
			})
			out, err := cmd.CombinedOutput()
			if (err != nil) != (wantError != "") || !strings.Contains(filepath.ToSlash(string(out)), wantError) {
				t.Fatalf("dev prepare: %v, expected error containing %q\n%s", err, wantError, out)
			}
		}
		sql := filepath.Join(root, "internal/catalog/widgets.sql")
		report := filepath.Join(root, "internal/reports/stock.sql")
		writeMakeFlowFile(t, sql, "-- name: Listed :many\nSELECT id, labels, name, enabled, created_at FROM widgets ORDER BY id;\n")
		if _, err := schema.Exec("CREATE TABLE inventory (widget_id INTEGER PRIMARY KEY, warehouse VARCHAR(80) NOT NULL)"); err != nil {
			t.Fatal(err)
		}
		writeMakeFlowFile(t, report, `-- orm:queries
-- name: Total :one
SELECT i.warehouse, COUNT(*) AS total
FROM widgets AS w
JOIN inventory AS i ON i.widget_id = w.id
GROUP BY i.warehouse
ORDER BY total DESC, i.warehouse
LIMIT 1;
`)
		prepare("")
		for _, dir := range []string{"catalog", "reports"} {
			if !ormtool.CurrentOutput(filepath.Join(root, "internal", dir, "queries_gen.go")) {
				t.Fatalf("missing publication stamp for %s", dir)
			}
		}
		queries := read("internal/catalog/queries_gen.go")
		if !strings.Contains(queries, " Listed(") || !strings.Contains(read("internal/reports/queries_gen.go"), " Total(") {
			t.Fatal("missing generated methods")
		}
		run(bin, args...)
		if read("internal/catalog/queries_gen.go") != queries {
			t.Fatal("maker lost SQL methods")
		}
		reportTest := filepath.Join(root, "internal/reports/stock_test.go")
		writeMakeFlowFile(t, reportTest, nativeReportTest)
		run(bin, "build")
		run("go", "test", "-mod=readonly", "./internal/catalog", "./internal/reports")
		if err := os.Remove(reportTest); err != nil {
			t.Fatal(err)
		}
		previous := read("internal/reports/queries_gen.go")
		writeMakeFlowFile(t, sql, "-- name: Renamed :many\nSELECT id, labels, name, enabled, created_at FROM widgets ORDER BY id;\n")
		writeMakeFlowFile(t, report, "-- orm:queries\n-- name: Total :one\nSELECT missing_column FROM widgets;\n")
		prepare("internal/reports")
		if read("internal/catalog/queries_gen.go") != queries || read("internal/reports/queries_gen.go") != previous {
			t.Fatal("invalid report published partial changes")
		}
		if err := os.Remove(report); err != nil {
			t.Fatal(err)
		}
		prepare("")
		if _, err := os.Stat(filepath.Join(root, "internal/reports/queries_gen.go")); !os.IsNotExist(err) {
			t.Fatalf("stale standalone report: %v", err)
		}
		if got := read("internal/catalog/queries_gen.go"); strings.Contains(got, " Listed(") || !strings.Contains(got, " Renamed(") {
			t.Fatal("stale model method")
		}
	})
}

// nativeSessionTest checks persisted state independently of the generated queries.
const nativeSessionTest = `package catalog

import (
	"context"
	"errors"
	"testing"

	"example.com/native/internal/resources/database"
	"goforj.dev/orm"
)

// TestSession checks native writes, scoped reads and rollback against the same pool.
func TestSession(t *testing.T) {
	ctx := t.Context()
	c := database.NewIsolatedSQLiteConnections(t.TempDir(), "app")
	defer c.Close(ctx)
	db, err := database.NewORM(c)
	if err != nil { t.Fatal(err) }
	pool, _, err := c.DefaultSQL()
	if err != nil { t.Fatal(err) }
	if _, err := pool.Exec("CREATE TABLE widgets(id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, enabled BOOLEAN NOT NULL DEFAULT 1, created_at DATETIME NULL, labels TEXT)"); err != nil { t.Fatal(err) }
	widget := Widget{Name: "keep", Enabled: true, Labels: []string{"blue"}}
	widgets := db.Query[Widget]()
	if err := widgets.Insert(ctx, &widget); err != nil { t.Fatal(err) }
	checkLabels := func(want string) {
		t.Helper()
		var stored string
		if err := pool.QueryRow("SELECT labels FROM widgets WHERE id = ?", widget.ID).Scan(&stored); err != nil || stored != want {
			t.Fatalf("stored labels %q, want %q: %v", stored, want, err)
		}
	}
	checkLabels("[\"blue\"]")
	if err := widgets.UpdateOne(ctx, widget.ID, Widgets().Labels.Set([]string{"red"})); err != nil { t.Fatal(err) }
	checkLabels("[\"red\"]")
	got, err := widgets.ByID(ctx, widget.ID)
	if err != nil || len(got.Labels) != 1 || got.Labels[0] != "red" {
		t.Fatalf("loaded labels %v: %v", got.Labels, err)
	}

    undo := errors.New("undo")
	check := func(ctx context.Context, tx orm.DB) error {
		if err := tx.Query[Widget]().Insert(ctx, &Widget{Name:"undo",Enabled:true}); err != nil { return err }
		if n, err := tx.Query[Widget]().Enabled().Count(ctx); err != nil || n != 2 { t.Fatalf("count %d: %v",n,err) }
		return undo
	}
	if err := db.Transaction(ctx, func(tx orm.DB) error { return check(ctx,tx) }); !errors.Is(err,undo) { t.Fatal(err) }
	other, err := c.Connection("other")
    if err != nil { t.Fatal(err) }
    if _, err := other.Query[Widget]().Count(ctx); err == nil { t.Fatal("named pool shared default schema") }
    var names string
	if err := pool.QueryRow("SELECT group_concat(name) FROM widgets").Scan(&names); err != nil || names != "keep" { t.Fatalf("after rollback: %s, %v",names,err) }
}
`

// nativeReportTest exercises the generated method against rows inserted independently.
const nativeReportTest = `package reports

import (
	"testing"

	"example.com/native/internal/catalog"
	"example.com/native/internal/resources/database"
)

// TestStock checks model and standalone SQL against the same application session.
func TestStock(t *testing.T) {
	ctx := t.Context()
	c := database.NewIsolatedSQLiteConnections(t.TempDir(), "app")
	defer c.Close(ctx)
	db, err := database.NewORM(c)
	if err != nil {
		t.Fatal(err)
	}
	pool, _, err := c.DefaultSQL()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec("CREATE TABLE widgets(id INTEGER PRIMARY KEY, name TEXT NOT NULL, enabled BOOLEAN NOT NULL, created_at DATETIME, labels TEXT)"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec("INSERT INTO widgets VALUES(1, 'A', 1, NULL, '[\"blue\"]'), (2, 'B', 0, NULL, '[]')"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec("CREATE TABLE inventory (widget_id INTEGER PRIMARY KEY, warehouse VARCHAR(80) NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec("INSERT INTO inventory VALUES (1, 'West'), (2, 'West')"); err != nil {
		t.Fatal(err)
	}
	widgets, err := db.Query[catalog.Widget]().Listed().All(ctx)
	if err != nil || len(widgets) != 2 || widgets[0].Name != "A" || len(widgets[0].Labels) != 1 || widgets[0].Labels[0] != "blue" {
		t.Fatalf("listed widgets = %v, %v", widgets, err)
	}
	row, err := Stock{}.Query(db).Total(ctx)
	if err != nil || row.Warehouse != "West" || row.Total != 2 {
		t.Fatalf("stock report = %v, %v", row, err)
	}
}
`
