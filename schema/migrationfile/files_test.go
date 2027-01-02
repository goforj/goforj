package migrationfile

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"goforj.dev/internal/dbscaffold"
)

// TestCreateCommentsBothDirections keeps the paired examples visible in each new migration.
func TestCreateCommentsBothDirections(t *testing.T) {
	root := filepath.Join(t.TempDir(), "migrations")
	path, err := Create(root, "example.com/shop", "app", "default", "2026_01_01_000001_create_orders", "CreateOrders")
	if err != nil {
		t.Fatal(err)
	}
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, example := range []string{
		`func (CreateOrders) Up(s *schema.Editor) {
	// New table
	// s.CreateTable("widgets",
	//     schema.ID("id"),
	//     schema.Text("name"),
	// )

	// Existing table: s.AddColumn("widgets", schema.Text("label").Nullable())
}`,
		`func (CreateOrders) Down(s *schema.Editor) {
	// New table: s.DropTable("widgets")
	// Existing table: s.DropColumn("widgets", "label")
}`,
	} {
		if !strings.Contains(string(source), example) {
			t.Fatalf("generated migration omitted guidance:\n%s", source)
		}
	}
}

// TestPlainMigrationNames keeps helper and test files out of generated catalogs.
func TestPlainMigrationNames(t *testing.T) {
	const id = "2026_01_01_000001_add_users"
	root := filepath.Join(t.TempDir(), "migrations")
	if _, err := Create(root, "example.com/app", "app", "default", id, "Migrations"); err == nil {
		t.Fatal("accepted reserved stream declaration name")
	}
	if _, err := Create(root, "example.com/app", "app", "default", id+"_", "AddUsers"); err == nil {
		t.Fatal("accepted an ambiguous trailing underscore")
	}
	for _, suffix := range []string{"_test", "_linux", "_amd64"} {
		path, err := Create(root, "example.com/app", "app", "default", id+suffix, "AddUsers")
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := ID(filepath.Base(path)); !ok || got != id+suffix || filepath.Base(path) != id+suffix+"_.go" {
			t.Fatal(path, got, ok)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	path, err := Create(root, "example.com/app", "app", "default", id, "AddUsers")
	if err != nil || filepath.Base(path) != id+".go" {
		t.Fatal(path, err)
	}
	for _, name := range []string{"migrations.go", "helper.go", id + "_test.go"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("package migrations"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := Sync(root, "example.com/app"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "migration_catalog_gen.go"))
	if err != nil || strings.Contains(string(data), id) || !strings.Contains(string(data), "&appDefault.Migrations") {
		t.Fatal(string(data), err)
	}
}

// TestCatalogTracksStreams verifies move, removal, duplicate detection and deterministic regeneration.
func TestCatalogTracksStreams(t *testing.T) {
	root := t.TempDir()
	const module = "example.com/app"
	const id = "2026_01_01_000001_add_status"
	if err := os.WriteFile(filepath.Join(root, "migrations.go"), []byte("package migrations"), 0644); err != nil {
		t.Fatal(err)
	}
	_, err := Create(root, module, "app", "default", id, "AddStatus")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Create(root, module, "app", "default", id, "AddStatus"); err == nil {
		t.Fatal("overwrote existing source")
	}
	if _, err := Create(root, module, "app", "default", "2026_01_02_000001_add_status", "AddStatus"); err == nil {
		t.Fatal("duplicate type compiled")
	}
	for _, name := range []string{"../bad", "x/y", "."} {
		if _, err := Create(root, module, "app", name, id, "AddStatus"); err == nil {
			t.Fatal(name)
		}
	}
	if _, err := Create(root, module, "billing", "archive", id, "AddStatus"); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "migration_catalog_gen.go")
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{module + "/migrations/app/default", module + "/migrations/billing/archive", `"billing/archive"`} {
		if !strings.Contains(string(before), want) {
			t.Fatal(string(before))
		}
	}
	if err := Sync(root, module); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(file)
	if string(before) != string(after) {
		t.Fatal("unstable catalog")
	}
	for _, d := range []string{"app", "billing"} {
		if err := os.RemoveAll(filepath.Join(root, d)); err != nil {
			t.Fatal(err)
		}
	}
	if err := Sync(root, module); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(file); err != nil || !strings.Contains(string(data), "var registry = migrate.Catalog{}") {
		t.Fatal("missing empty catalog", err)
	}
}

// TestExistingStreamChangesOnlyTheNewFile keeps the stream wiring stable for ordinary additions.
func TestExistingStreamChangesOnlyTheNewFile(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "migrations.go"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	const module = "example.com/shop"
	first, err := Create(root, module, "billing", "default", "2026_01_01_000001_first", "First")
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{first, filepath.Join(filepath.Dir(first), streamFile), filepath.Join(root, "migration_catalog_gen.go")}
	before := make([]os.FileInfo, len(paths))
	for i, path := range paths {
		before[i], err = os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Create(root, module, "billing", "default", "2026_01_02_000001_second", "Second"); err != nil {
		t.Fatal(err)
	}
	for i, path := range paths {
		after, err := os.Stat(path)
		if err != nil || !os.SameFile(before[i], after) || !before[i].ModTime().Equal(after.ModTime()) {
			t.Fatalf("adding a migration rewrote %s: %v", path, err)
		}
	}
}

// TestCatalogNamespacesImports keeps identical migration types from distinct Apps and connections addressable.
func TestCatalogNamespacesImports(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "migrations.go"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	const module = "example.com/shop"
	streams := []struct{ app, connection, alias string }{
		{"billing", "default", "billingDefault"},
		{"reporting", "default", "reportingDefault"},
		{"billing", "ledger", "billingLedger"},
		{"billing-api", "default", "billingApiDefault"},
		{"billing_api", "default", "billingApiDefault_2"},
		{"2fa", "default", "stream2faDefault"},
		{"migration", "plan", "migrationPlan_2"},
	}
	for _, tc := range streams {
		if _, err := Create(root, module, tc.app, tc.connection, "2026_01_01_000001_create_invoices", "CreateInvoices"); err != nil {
			t.Fatal(err)
		}
	}
	body, err := os.ReadFile(filepath.Join(root, "migration_catalog_gen.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range streams {
		path := module + "/migrations/" + tc.app + "/" + tc.connection
		if !strings.Contains(string(body), tc.alias+" "+strconv.Quote(path)) || !strings.Contains(string(body), "&"+tc.alias+".Migrations") {
			t.Fatalf("expected catalog to use %s for %s:\n%s", tc.alias, path, body)
		}
	}
}

// TestCatalogRejectsMalformedSources covers files edited or added outside the generator.
func TestCatalogRejectsMalformedSources(t *testing.T) {
	for _, tc := range []struct{ path, source string }{
		{"2026_01_01_000000_x_linux.go", "package migrations"},
		{"nested/too/deep/2026_01_01_000000_x.go", "package migrations"},
		{"bad dir/2026_01_01_000000_x.go", "package migrations"},
		{"2026_01_01_000000_x.go", "package migrations; type Change struct{};func(Change)Up(){}"},
		{"app/default/2026_01_01_000000_x.go", "bad Go"},
		{"app/default/2026_01_01_000000_x.go", "package migrations; type Change struct{}; func(Change) Up(){}"},
		{"app/default/2026_01_01_000000_x.go", "package migrations"},
		{"app/default/2026_01_01_000000_x.go", "package migrations; type x struct{};func(x)Up(){}"},
	} {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "migrations.go"), nil, 0644); err != nil {
			t.Fatal(err)
		}
		f := filepath.Join(root, tc.path)
		if err := os.MkdirAll(filepath.Dir(f), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(tc.source), 0644); err != nil {
			t.Fatal(err)
		}
		if err := Sync(root, "example.com/app"); err == nil {
			t.Fatalf("accepted %s: %s", tc.path, tc.source)
		}
	}
}

// TestConcurrentCreateAndRemove retains both sources when separate maker processes refresh the catalog.
func TestConcurrentCreateAndRemove(t *testing.T) {
	root := filepath.Join(t.TempDir(), "migrations")
	if err := os.Mkdir(root, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "migrations.go"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	errs := make(chan error, 2)
	for _, name := range []string{"First", "Second"} {
		go func() {
			_, err := Create(root, "example.com/app", "app", "default", "2026_01_01_000000_"+strings.ToLower(name), name)
			errs <- err
		}()
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(root, "migration_catalog_gen.go")
	b, err := os.ReadFile(file)
	if err != nil || strings.Count(string(b), "&appDefault.Migrations") != 1 {
		t.Fatal(string(b), err)
	}
	before := string(b)
	for _, preview := range []bool{true, false} {
		paths, err := Remove(root, "example.com/app", filepath.Join(root, "app", "default"), "first", preview)
		if err != nil || len(paths) != 1 {
			t.Fatal(paths, err)
		}
		b, err = os.ReadFile(file)
		if err != nil || string(b) != before {
			t.Fatal(string(b), err)
		}
	}
	if _, err := Remove(root, "example.com/app", filepath.Dir(root), "second", false); err == nil {
		t.Fatal("removed outside migration tree")
	}
	broken := filepath.Join(root, "2026_01_01_000000_broken.go")
	if err := os.WriteFile(broken, []byte("broken Go"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Remove(root, "example.com/app", filepath.Join(root, "app", "default"), "second", false); err == nil {
		t.Fatal("failed catalog was published")
	}
	if _, err := os.Stat(filepath.Join(root, "app", "default", "2026_01_01_000000_second.go")); err != nil {
		t.Fatal("source lost during failed removal", err)
	}
}

// TestRemoveMatchesCompleteName protects migrations whose name ends with the requested name.
func TestRemoveMatchesCompleteName(t *testing.T) {
	root := filepath.Join(t.TempDir(), "migrations")
	if err := os.Mkdir(root, 0755); err != nil {
		t.Fatal(err)
	}
	remove := []string{"2026_01_01_000001_users.go"}
	keep := []string{"users.up.sql", "001_users.mysql.down.sql", "users.go", "001_users.go", "2026_01_01_000002_users_test.go", "002_drop_users.up.sql", "2026_01_01_000002_create_users.go"}
	for _, file := range append(remove, keep...) {
		if err := os.WriteFile(filepath.Join(root, file), []byte("source"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, preview := range []bool{true, false} {
		paths, err := Remove(root, "example.com/project", root, "users", preview)
		if preview {
			if _, err := os.Stat(filepath.Join(filepath.Dir(root), "_data")); !os.IsNotExist(err) {
				t.Fatal("preview created a catalog lock")
			}
		}
		if err != nil || len(paths) != len(remove) {
			t.Fatal(paths, err)
		}
		for _, file := range remove {
			_, err := os.Stat(filepath.Join(root, file))
			if (preview && err != nil) || (!preview && !os.IsNotExist(err)) {
				t.Fatal(file, err)
			}
		}
	}
	for _, file := range keep {
		if data, err := os.ReadFile(filepath.Join(root, file)); err != nil || string(data) != "source" {
			t.Fatal(file, err)
		}
	}
}

// TestMigrationRegistrationChecks catches repeated registration and excluded files before publishing a stream.
func TestMigrationRegistrationChecks(t *testing.T) {
	for _, tc := range []struct{ name, prefix, imports, registration, want string }{
		{name: "value", registration: "Migrations.Add(First{})"},
		{name: "pointer", registration: "Migrations.Add(&First{})"},
		{name: "constructor", registration: "Migrations.Add(new(First))"},
		{name: "twice", registration: "Migrations.Add(First{}); Migrations.Add(First{})", want: "only once"},
		{name: "tagged", prefix: "//go:build linux\n\n", registration: "Migrations.Add(First{})", want: "build constraints"},
		{name: "old tag", prefix: "// +build linux\n\n", registration: "Migrations.Add(First{})", want: "build constraints"},
		{name: "cgo", imports: "import \"C\"\n", registration: "Migrations.Add(First{})", want: "cgo import"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "2026_01_01_000000_first.go")
			src := tc.prefix + "package migrations\n" + tc.imports + "type First struct{}\nfunc (First) Up(){}\nfunc init(){" + tc.registration + "}"
			if err := os.WriteFile(file, []byte(src), 0644); err != nil {
				t.Fatal(err)
			}
			got, err := migrationType(file, dbscaffold.Standalone)
			if tc.want == "" {
				if err != nil || got != "First" {
					t.Fatal(got, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

// TestCreateBeforeDatabaseSetupRejectsDuplicateTypes keeps CLI-only migration packages buildable.
func TestCreateBeforeDatabaseSetupRejectsDuplicateTypes(t *testing.T) {
	root := filepath.Join(t.TempDir(), "migrations")
	const module = "example.com/cli"
	original, err := Create(root, module, "app", "default", "2026_01_01_000001_first", "AddInvoices")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Create(root, module, "app", "default", "2026_01_02_000001_second", "AddInvoices"); err == nil || !strings.Contains(err.Error(), "duplicate migration type") {
		t.Fatalf("duplicate receiver: %v", err)
	}
	if _, err := os.Stat(original); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(original), "2026_01_02_000001_second.go")); !os.IsNotExist(err) {
		t.Fatal("duplicate source survived", err)
	}
	if _, err := Create(root, module, "billing", "default", "2026_01_02_000001_second", "AddInvoices"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "migration_catalog_gen.go")); !os.IsNotExist(err) {
		t.Fatal("catalog created before database setup", err)
	}
}

// TestSyncRejectsUnimportableStreams directs hand-ported sources to the correct directory.
func TestSyncRejectsUnimportableStreams(t *testing.T) {
	for _, tc := range []struct{ dir, want string }{
		{"vendor/default", "vendor.migrations/default"},
		{"billing/internal", "billing/internal.migrations"},
	} {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "migrations.go"), nil, 0644); err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(root, tc.dir)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, streamFile), nil, 0644); err != nil {
			t.Fatal(err)
		}
		if err := Sync(root, "example.com/app"); err == nil || !strings.Contains(err.Error(), "to migrations/"+tc.want) {
			t.Fatalf("sync %s: %v", tc.dir, err)
		}
	}
}

// TestDatabaseStreamImports checks that the editor, stream and catalog share one type identity.
func TestDatabaseStreamImports(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "migrations")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "migrations.go"), []byte("package migrations\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/shop\nrequire goforj.dev/database v0.1.0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	path, err := Create(root, "example.com/shop", "shop", "billing", "2026_01_01_000001_create_orders", "CreateOrders")
	if err != nil {
		t.Fatal(err)
	}
	if err := Sync(root, "example.com/shop"); err != nil {
		t.Fatal(err)
	}
	for file, pkg := range map[string]string{
		path: "schema",
		filepath.Join(filepath.Dir(path), "migration_stream_gen.go"): "migrate",
		filepath.Join(root, "migration_catalog_gen.go"):              "migrate",
	} {
		data, err := os.ReadFile(file)
		if err != nil || !strings.Contains(string(data), strconv.Quote("goforj.dev/database/"+pkg)) {
			t.Fatalf("%s: %v\n%s", file, err, data)
		}
	}
}

// TestMixedRuntimeFailsBeforeMigration protects user files and the current catalog during a partial conversion.
func TestMixedRuntimeFailsBeforeMigration(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "migrations")
	for file, data := range map[string]string{
		"internal/resources/database/orm.go":  "package database\nimport \"goforj.dev/database/orm\"",
		"migrations/migrations.go":            "package migrations\n",
		"migrations/migration_catalog_gen.go": "package migrations\nimport \"goforj.dev/migrate\"",
	} {
		path := filepath.Join(dir, file)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Create(root, "example.com/shop", "app", "default", "2026_01_01_000001_create_orders", "CreateOrders"); err == nil {
		t.Fatal("created a migration with mixed runtime imports")
	}
	if err := Sync(root, "example.com/shop"); err == nil {
		t.Fatal("replaced a catalog with mixed runtime imports")
	}
	if files, err := filepath.Glob(filepath.Join(root, "app", "default", "*.go")); err != nil || len(files) > 0 {
		t.Fatalf("files from failed migration: %v, %v", files, err)
	}
}

// TestPartialConversionDoesNotPublish covers projects whose root catalog was deleted before regeneration.
func TestPartialConversionDoesNotPublish(t *testing.T) {
	const change = "2026_01_01_000001_create_orders.go"
	for _, tc := range []struct{ name, module, source, stream string }{
		{"old editor", "goforj.dev/database", "goforj.dev/schema", "goforj.dev/database/migrate"},
		{"old stream", "goforj.dev/database", "goforj.dev/database/schema", "goforj.dev/migrate"},
		{"new editor", "goforj.dev/orm", "goforj.dev/database/schema", "goforj.dev/migrate"},
		{"new stream", "goforj.dev/orm", "goforj.dev/schema", "goforj.dev/database/migrate"},
		{"malformed stream", "goforj.dev/orm", "goforj.dev/schema", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "migrations", "app", "default")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			stream := "package migrations\nimport " + strconv.Quote(tc.stream) + "\nvar Migrations migrate.Set\n"
			if tc.stream == "" {
				stream = "package migrations\nimport ("
			}
			files := map[string]string{
				filepath.Join(root, "go.mod"):                      "module example.com/shop\nrequire " + tc.module + " v0.1.0\n",
				filepath.Join(root, "migrations", "migrations.go"): "package migrations\n",
				filepath.Join(dir, streamFile):                     stream,
				filepath.Join(dir, change):                         "package migrations\nimport editor " + strconv.Quote(tc.source) + "\ntype Orders struct{}\nfunc (Orders) Up(s *editor.Editor){}\nfunc init(){Migrations.Add(Orders{})}\n",
			}
			for name, body := range files {
				if err := os.WriteFile(name, []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			migrations := filepath.Join(root, "migrations")
			if err := Sync(migrations, "example.com/shop"); err == nil || (tc.stream != "" && !strings.Contains(err.Error(), "align the migration imports")) {
				t.Fatalf("expected a migration import conflict, got %v", err)
			}
			if _, err := Create(migrations, "example.com/shop", "app", "default", "2026_01_02_000001_add_email", "AddEmail"); err == nil {
				t.Fatal("created a migration during a partial conversion")
			}
			if _, err := os.Stat(filepath.Join(migrations, "migration_catalog_gen.go")); !os.IsNotExist(err) {
				t.Fatalf("published catalog: %v", err)
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 {
				t.Fatalf("changed stream contents: %v %v", entries, err)
			}
			for name, want := range files {
				if got, err := os.ReadFile(name); err != nil || string(got) != want {
					t.Fatalf("changed %s: %q, %v", name, got, err)
				}
			}
		})
	}
}
