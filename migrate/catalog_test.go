package migrate

import (
	"path/filepath"
	"strings"
	"testing"

	"goforj.dev/schema"
	_ "goforj.dev/sqlite"
)

// addStatus represents a new migration added to an upgraded Project.
type addStatus struct{}

// Up modifies the table created by a historical SQL migration.
func (addStatus) Up(s *schema.Editor) {
	s.AddColumn("invoices", schema.String("status", 16).Default("open"))
}

// Down preserves historical data when rolling back the typed change.
func (addStatus) Down(s *schema.Editor) { s.DropColumn("invoices", "status") }

// TestUpgradeRetainsAppliedNames verifies ported migrations respect existing history and data.
func TestUpgradeRetainsAppliedNames(t *testing.T) {
	cat := Catalog{
		"app/default":     {"2026_01_01_000000_one.go": addStatus{}, "2026_01_01_000000_three.go": addStatus{}},
		"billing/archive": {"2026_01_01_000000_one.go": addStatus{}},
	}
	if all := cat.Plan("app", "", true); len(all) != 2 || all[1].DatabaseConnection != "billing_archive" {
		t.Fatal(all)
	}
	if billing := cat.ForApp("billing"); len(billing) != 1 || billing[0].Connection != "archive" {
		t.Fatal(billing)
	}
	stream := cat.Plan("app", "default", false)[0]
	changes, err := cat.Select(stream)
	if err != nil || len(changes) != 2 {
		t.Fatal(changes, err)
	}
	db, err := openTestSQL(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	for _, sql := range []string{"CREATE TABLE migrations(id INTEGER PRIMARY KEY, name TEXT UNIQUE, applied_at DATETIME)", "INSERT INTO migrations(name) VALUES ('2026_01_01_000000_one')", "CREATE TABLE invoices(id INTEGER PRIMARY KEY)", "INSERT INTO invoices VALUES(1)"} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	preview, err := Run(t.Context(), db.conn, "sqlite", changes, Options{Preview: true})
	if err != nil || len(preview) != 1 || db.Migrator().HasColumn("migrations", "source_path") {
		t.Fatal(preview, err)
	}
	r, err := Run(t.Context(), db.conn, "sqlite", changes, Options{})
	if err != nil || len(r) != 1 {
		t.Fatal(r, err)
	}
	var count int
	if err := db.Raw("SELECT COUNT(*) FROM invoices WHERE id IN (1,2) AND status='open'").Scan(&count).Error; err != nil || count != 1 {
		t.Fatal(count, err)
	}
	r, err = Run(t.Context(), db.conn, "sqlite", changes, Options{Rollback: true, Step: 1})
	if err != nil || len(r) != 1 || r[0].Name != "2026_01_01_000000_three" || db.Migrator().HasColumn("invoices", "status") {
		t.Fatal(r, err)
	}
	if err := db.Raw("SELECT COUNT(*) FROM migrations").Scan(&count).Error; err != nil || count != 1 {
		t.Fatal(count, err)
	}
	cat["APP/default"] = &Set{"2026_01_01_000000_one.go": addStatus{}}
	for _, selector := range []Stream{stream, {}, {App: " APP ", Connection: "DEFAULT"}} {
		if _, err := cat.Select(selector); err == nil || !strings.Contains(err.Error(), "duplicate") {
			t.Fatalf("conflicting migrations accepted for %+v: %v", selector, err)
		}
	}
}

// TestRollbackRequiresHistoryDeletion verifies that a rejected history delete also undoes transactional DDL.
func TestRollbackRequiresHistoryDeletion(t *testing.T) {
	for _, failure := range []struct{ sql, want string }{
		{"SELECT RAISE(IGNORE)", "history entry disappeared"},
		{"SELECT RAISE(ABORT,'history protected')", "history protected"},
	} {
		t.Run(failure.want, func(t *testing.T) {
			db, err := openTestSQL(filepath.Join(t.TempDir(), "db"))
			if err != nil {
				t.Fatal(err)
			}
			pool, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { pool.Close() })
			if err := db.Exec("CREATE TABLE invoices(id INTEGER PRIMARY KEY)").Error; err != nil {
				t.Fatal(err)
			}
			changes := []Change{Typed("app", "default", "status", "status.go", addStatus{})}
			if _, err := Run(t.Context(), db.conn, "sqlite", changes, Options{}); err != nil {
				t.Fatal(err)
			}
			if err := db.Exec("CREATE TRIGGER protect_history BEFORE DELETE ON migrations BEGIN " + failure.sql + "; END").Error; err != nil {
				t.Fatal(err)
			}
			if _, err := Run(t.Context(), db.conn, "sqlite", changes, Options{Rollback: true}); err == nil || !strings.Contains(err.Error(), failure.want) {
				t.Fatalf("rollback error = %v", err)
			}
			if !db.Migrator().HasColumn("invoices", "status") {
				t.Fatal("column lost despite rejected rollback")
			}
		})
	}
}

// TestInvalidCatalogPath rejects a malformed entry before selecting runnable changes.
func TestInvalidCatalogPath(t *testing.T) {
	for _, path := range []string{"invalid", "app//name.go", "app/default/nested/name.go", "app/default/helper.go"} {
		if _, err := (Catalog{path: {}}).Select(Stream{}); err == nil {
			t.Fatal(path)
		}
	}
}

// TestInvalidSetFilename catches malformed catalog literals before execution.
func TestInvalidSetFilename(t *testing.T) {
	if _, err := (Catalog{"app/default": {"helper.go": addStatus{}}}).Select(Stream{}); err == nil {
		t.Fatal("accepted a helper filename")
	}
}

// TestSetRequiresMigrationCaller keeps helper names out of database history.
func TestSetRequiresMigrationCaller(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("accepted registration from a test file")
		}
	}()
	var set Set
	set.Add(addStatus{})
}

// TestNegativeStepPreservesHistory prevents a bad limit from expanding into an unlimited rollback.
func TestNegativeStepPreservesHistory(t *testing.T) {
	db, err := openTestSQL(filepath.Join(t.TempDir(), "step.db"))
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	if err := db.Exec("CREATE TABLE invoices(id INTEGER PRIMARY KEY)").Error; err != nil {
		t.Fatal(err)
	}
	changes := []Change{Typed("app", "default", "status", "status.go", addStatus{})}
	for _, opts := range []Options{{Step: -1}, {Preview: true, Step: -1}} {
		if _, err := Run(t.Context(), db.conn, "sqlite", changes, opts); err == nil || db.Migrator().HasTable("migrations") {
			t.Fatal(opts, err)
		}
	}
	if _, err := Run(t.Context(), db.conn, "sqlite", changes, Options{}); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(t.Context(), db.conn, "sqlite", changes, Options{Rollback: true, Step: -1}); err == nil {
		t.Fatal("accepted a negative rollback limit")
	}
	var n int64
	if err := db.Table("migrations").Count(&n).Error; err != nil || n != 1 || !db.Migrator().HasColumn("invoices", "status") {
		t.Fatal(n, err)
	}
}

// TestReservedStreamSourcePath keeps stored ownership independent of Go import restrictions.
func TestReservedStreamSourcePath(t *testing.T) {
	const file = "2026_01_01_000001_add_status.go"
	catalog := Catalog{"vendor/internal": {file: addStatus{}}}
	streams := catalog.ForApp("vendor")
	if len(streams) != 1 || streams[0].DatabaseConnection != "vendor_internal" {
		t.Fatal(streams)
	}
	changes, err := catalog.Select(streams[0])
	if err != nil || len(changes) != 1 {
		t.Fatal(changes, err)
	}
	change := changes[0]
	if change.app != "vendor" || change.connection != "internal" || change.path != "vendor.migrations/internal.migrations/"+file {
		t.Fatal(change)
	}
}
