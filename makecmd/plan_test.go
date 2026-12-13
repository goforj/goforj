package makecmd

import (
	"bytes"
	"database/sql"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"goforj.dev/console"
	"goforj.dev/makecmd/internal/makertest"
	"goforj.dev/sqlite"
)

// makerTree includes directories and permissions so even an empty package or a mode change fails a preview.
func makerTree(t *testing.T) map[string]string {
	t.Helper()
	tree := map[string]string{}
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		tree[path] = info.Mode().String()
		if info.Mode().IsRegular() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			tree[path] += string(data)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

// checkPreview exercises both CLI paths against the same unchanged fixture used for application.
func checkPreview(t *testing.T, cmd interface{ Run() error }, dry, diff *bool) string {
	t.Helper()
	before := makerTree(t)
	defer console.SetDefault(console.Default())
	var out bytes.Buffer
	console.SetDefault(console.New(console.Config{Stdout: &out, Color: console.ColorNever, Width: 100}))
	for _, flag := range []*bool{dry, diff} {
		out.Reset()
		*flag = true
		err := cmd.Run()
		*flag = false
		if err != nil {
			t.Fatalf("%T preview: %v", cmd, err)
		}
		if !maps.Equal(before, makerTree(t)) {
			t.Fatalf("%T preview changed project", cmd)
		}
		if !strings.Contains(out.String(), "No files written") {
			t.Fatalf("missing preview: %s", out.String())
		}
		if flag == dry && strings.Contains(out.String(), "@@") {
			t.Fatalf("unexpected patch: %s", out.String())
		}
	}
	return out.String()
}

// TestMakerPreviewSpecialCases covers catalog generation, queue secret isolation and SQLite schema reads.
func TestMakerPreviewSpecialCases(t *testing.T) {
	t.Chdir(t.TempDir())
	makertest.WriteFile(t, "go.mod", "module example.com/blog\n")
	makertest.WriteFile(t, ".env", "# Queue\nQUEUE_DRIVER=redis\nQUEUE_PASSWORD=private-token\nQUEUE_POSTS_WORKERS=3\n")
	q := &QueueCmd{Name: "posts", Workers: 4}
	if out := checkPreview(t, q, &q.DryRun, &q.Diff); !strings.Contains(out, "~ QUEUE_POSTS_WORKERS=4") || strings.Contains(out, "private-token") {
		t.Fatal(out)
	}
	event := &EventCmd{Name: "blog:published", Open: true, EditorCommand: "invalid-editor"}
	if out := checkPreview(t, event, &event.DryRun, &event.Diff); !strings.Contains(out, "+type PublishedEvent") {
		t.Fatal(out)
	}
	makertest.WriteFile(t, "migrations/migrations.go", "package migrations\n")
	migration := &MigrationCmd{Name: "create_posts"}
	if out := checkPreview(t, migration, &migration.DryRun, &migration.Diff); !strings.Contains(out, "migration_catalog_gen.go") || !strings.Contains(out, "+type CreatePosts") {
		t.Fatal(out)
	}
	db, err := sql.Open(sqlite.DriverName, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE posts (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	makertest.WriteFile(t, "internal/resources/database/connections.go", "package database\ntype ScopedConnections struct{}\n")
	model := NewModelCmd(func() (*sql.DB, string, error) { return db, "sqlite", nil })
	model.Table = "posts"
	if out := checkPreview(t, model, &model.DryRun, &model.Diff); !strings.Contains(out, "NewPostRepo") || !strings.Contains(out, "inject_repositories_app.go") {
		t.Fatal(out)
	}
}

// TestControllerPlanFailure verifies preflight, Wire rollback and protection of concurrent owner edits.
func TestControllerPlanFailure(t *testing.T) {
	t.Chdir(t.TempDir())
	makertest.WriteFile(t, "go.mod", "module example.com/blog\n")
	makertest.WriteFile(t, "app/routes.go", "package app\nfunc ProvideAppRoutes(\n) []web.Route {\nvar publicRoutes []web.Route\nreturn publicRoutes\n}\n")
	provider := "app/wire/inject_http_controllers_app.go"
	makertest.WriteFile(t, provider, "package wire\nvar custom = wire.NewSet()\n")
	cmd := &ControllerCmd{Name: "blog:posts", OutputDir: defaultControllerOutputDir}
	before := makerTree(t)
	if err := cmd.Run(); err == nil || !strings.Contains(err.Error(), "cannot register") || !maps.Equal(before, makerTree(t)) {
		t.Fatalf("missing registration: %v", err)
	}
	makertest.WriteFile(t, provider, "package wire\nvar appHttpControllerSet = wire.NewSet(existingProvider)\n")
	if out := checkPreview(t, cmd, &cmd.DryRun, &cmd.Diff); !strings.Contains(out, "existingProvider,") || !strings.Contains(out, "blogPosts.NewController,") {
		t.Fatal(out)
	}
	// A failed removal must retain both the implementation and the old routes.
	target := cmd.target()
	makertest.WriteFile(t, target.outputPath, "package posts\n")
	makertest.WriteFile(t, provider, "package wire\nvar broken = (")
	before = makerTree(t)
	cmd.Remove = true
	if err := cmd.Run(); err == nil || !maps.Equal(before, makerTree(t)) {
		t.Fatalf("invalid removal: %v", err)
	}
	cmd.Remove = false
	if err := os.RemoveAll("internal"); err != nil {
		t.Fatal(err)
	}
	makertest.WriteFile(t, provider, "package wire\nvar appHttpControllerSet = wire.NewSet(existingProvider)\n")
	if runtime.GOOS == "windows" {
		return
	}
	makertest.WriteFile(t, "app/wire/wire.go", "package wire\n")
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	wire := filepath.Join(dir, "wire")
	if err := os.WriteFile(wire, []byte("#!/bin/sh\nexit 1\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(provider, 0600); err != nil {
		t.Fatal(err)
	}
	before = makerTree(t)
	if err := cmd.Run(); err == nil || !strings.Contains(err.Error(), "wire generate") || !maps.Equal(before, makerTree(t)) {
		t.Fatalf("failed rollback: %v", err)
	}
	if err := os.WriteFile(wire, []byte("#!/bin/sh\necho '// owner edit' >> ../routes.go\nexit 1\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Run(); err == nil || !strings.Contains(err.Error(), "rollback") {
		t.Fatalf("missing rollback conflict: %v", err)
	}
	makertest.AssertContains(t, "app/routes.go", []string{"// owner edit"})
	makertest.AssertMissing(t, "internal")
}

// TestMakerPlanStaleInput protects concurrent writes made after the maker read a destination.
func TestMakerPlanStaleInput(t *testing.T) {
	t.Chdir(t.TempDir())
	var p makerPlan
	if _, err := p.createSource("Event", "internal/blog/event.go", []byte("package blog")); err != nil {
		t.Fatal(err)
	}
	makertest.WriteFile(t, "app.go", "package app\n")
	if _, err := p.read("app.go"); err != nil {
		t.Fatal(err)
	}
	if err := p.stage("app.go", []byte("package app\nvar x int\n")); err != nil {
		t.Fatal(err)
	}
	makertest.WriteFile(t, "app.go", "package app\n// owner change\n")
	before := makerTree(t)
	if err := p.apply(); err == nil || !maps.Equal(before, makerTree(t)) {
		t.Fatalf("stale plan: %v", err)
	}
}

// TestMigrationPreviewNestedTemp keeps temporary catalog copies out of the migration scan.
func TestMigrationPreviewNestedTemp(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	makertest.WriteFile(t, "go.mod", "module example.com/blog\n")
	makertest.WriteFile(t, "migrations/migrations.go", "package migrations\n")
	if err := os.Mkdir("migrations/zz-tmp", 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", filepath.Join(dir, "migrations", "zz-tmp"))
	cmd := &MigrationCmd{Name: "create_posts"}
	if out := checkPreview(t, cmd, &cmd.DryRun, &cmd.Diff); strings.Contains(out, "zz-tmp") || !strings.Contains(out, "create_posts") {
		t.Fatal(out)
	}
}
