//go:build integration

package forj

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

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
				Components: project.Components{CLI: true, WebAPI: true, DatabaseSQLite: true},
			},
		},
		ModuleReplaces: map[string]string{"goforj.dev": repo},
	})
	seedSQLiteMakeModelTable(t, filepath.Join(root, "_data", "sqlite", "app.db"))
	bin := testkit.EnsureIntegrationForjBinary(t)
	run := func(program string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), program, args...)
		cmd.Dir = root
		cmd.Env = testkit.IntegrationGoProcessEnv(t, map[string]string{"GOWORK": "off", "GOFORJ_TOOLCHAIN": "local"})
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
	args := []string{"make:model", "widgets", "--native", "--package", "catalog"}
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
	controller := "internal/hello/controller.go"
	code := strings.Replace(read(controller), "import (", "import (\n\t\"goforj.dev/orm\"", 1)
	code = strings.Replace(code, "func NewController(", "func NewController(db orm.DB, ", 1)
	writeMakeFlowFile(t, filepath.Join(root, controller), code)
	run(bin, "build")
	if strings.Count(read("app/wire/wire_gen.go"), "database.NewORM(") < 2 {
		t.Fatal("both production and HTTP test graphs must inject the session")
	}
	writeMakeFlowFile(t, filepath.Join(root, "internal/catalog/session_test.go"), nativeSessionTest)
	run("go", "test", "-mod=readonly", "./internal/catalog")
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
	if _, err := pool.Exec("CREATE TABLE widgets(id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, enabled BOOLEAN NOT NULL DEFAULT 1, created_at DATETIME NULL)"); err != nil { t.Fatal(err) }
	if err := db.Query[Widget]().Insert(ctx, &Widget{Name:"keep", Enabled:true}); err != nil { t.Fatal(err) }
	if _, err := db.Shard("other").Query[Widget]().Count(ctx); err == nil { t.Fatal("unconfigured shard") }
    undo := errors.New("undo")
	check := func(ctx context.Context, tx orm.DB) error {
		if err := tx.Query[Widget]().Insert(ctx, &Widget{Name:"undo",Enabled:true}); err != nil { return err }
		if n, err := tx.Query[Widget]().Enabled().Count(ctx); err != nil || n != 2 { t.Fatalf("count %d: %v",n,err) }
		return undo
	}
	if err := db.Transaction(ctx, func(tx orm.DB) error { return check(ctx,tx) }); !errors.Is(err,undo) { t.Fatal(err) }
	err = c.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.Query[Widget]().Count(ctx); err == nil { t.Fatal("escaped transaction") }
		if _, err := c.For(ctx).ORM("other"); err == nil { t.Fatal("crossed connections") }
		tx, err := c.For(ctx).ORM("default")
		if err != nil { return err }
		return check(ctx,tx)
	})
	if !errors.Is(err,undo) { t.Fatal(err) }
	var names string
	if err := pool.QueryRow("SELECT group_concat(name) FROM widgets").Scan(&names); err != nil || names != "keep" { t.Fatalf("after rollback: %s, %v",names,err) }
}
`
