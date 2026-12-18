package migrate

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"goforj.dev/schema"
	_ "goforj.dev/sqlite"
)

// rebuildParent exercises the table-copy sequence used by existing SQLite projects.
type rebuildParent struct{ omitParent bool }

// Up adds a label while preserving referencing rows.
func (r rebuildParent) Up(s *schema.Editor) { r.rebuild(s, ", label TEXT") }

// Down restores the original layout on a populated database.
func (r rebuildParent) Down(s *schema.Editor) { r.rebuild(s, "") }

// rebuild retains the surrounding pragmas from the original migration.
func (r rebuildParent) rebuild(s *schema.Editor, extra string) {
	s.SQL("PRAGMA foreign_keys = OFF")
	s.SQL("CREATE TABLE replacement (id INTEGER PRIMARY KEY" + extra + ")")
	if !r.omitParent {
		s.SQL("INSERT INTO replacement (id) SELECT id FROM parent")
	}
	s.DropTable("parent")
	s.SQL("ALTER TABLE replacement RENAME TO parent")
	s.SQL("PRAGMA foreign_keys = ON")
}

// parentFixture pins repeat checks to the same pooled connection to detect leaked settings.
func parentFixture(t *testing.T, fk bool) *session {
	t.Helper()
	dsn := fmt.Sprintf("%s?_pragma=foreign_keys(%t)&_pragma=busy_timeout(5000)", filepath.Join(t.TempDir(), "parent.db"), fk)
	db, err := openTestSQL(dsn)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { pool.Close() })
	for _, stmt := range []string{
		"CREATE TABLE parent (id INTEGER PRIMARY KEY)",
		"CREATE TABLE child (id INTEGER PRIMARY KEY, parent_id INTEGER REFERENCES parent(id) ON DELETE CASCADE)",
		"INSERT INTO parent VALUES (42)",
		"INSERT INTO child VALUES (17,42)",
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}
	return db
}

// checkParentFixture checks the actual child relationship as well as the connection setting.
func checkParentFixture(t *testing.T, db *session, fk bool) {
	t.Helper()
	var children int
	if err := db.Raw("SELECT COUNT(*) FROM child JOIN parent ON child.parent_id=parent.id WHERE child.id=17 AND parent.id=42").Scan(&children).Error; err != nil || children != 1 {
		t.Fatalf("surviving child rows = %d, err = %v", children, err)
	}
	var enabled bool
	if err := db.Raw("PRAGMA foreign_keys").Scan(&enabled).Error; err != nil || enabled != fk {
		t.Fatalf("foreign_keys = %t, want %t, err = %v", enabled, fk, err)
	}
}

// TestSQLiteParentRebuild verifies both directions, history and restoration on failure.
func TestSQLiteParentRebuild(t *testing.T) {
	for _, fk := range []bool{true, false} {
		t.Run(fmt.Sprint(fk), func(t *testing.T) {
			db := parentFixture(t, fk)
			for _, down := range []bool{false, true} {
				for _, broken := range []bool{true, false} {
					changes := []Change{Typed("app", "default", "parent", "parent.go", rebuildParent{broken})}
					opts := Options{Rollback: down, Preview: true}
					preview, err := Run(t.Context(), db.conn, "sqlite", changes, opts)
					if err != nil || len(preview) != 1 || preview[0].Statements[0] != "PRAGMA foreign_keys = OFF" {
						t.Fatal(preview, err)
					}
					opts.Preview = false
					got, err := Run(t.Context(), db.conn, "sqlite", changes, opts)
					if broken {
						if err == nil || !strings.Contains(err.Error(), "foreign_key_check: child") || len(got) != 0 {
							t.Fatal(got, err)
						}
					} else if err != nil || len(got) != 1 {
						t.Fatal(got, err)
					}
					checkParentFixture(t, db, fk)
					applied := down == broken
					var count int64
					if err := db.Table("migrations").Count(&count).Error; err != nil || (count == 1) != applied || db.Migrator().HasColumn("parent", "label") != applied {
						t.Fatal("schema/history disagree", count, applied, err)
					}
				}
			}
		})
	}
}

// TestSQLiteRebuildBoundaries checks pragma syntax separately from ordinary SQL and trigger bodies.
func TestSQLiteRebuildBoundaries(t *testing.T) {
	for _, tt := range []struct {
		sql              []string
		rebuild, invalid bool
	}{
		{[]string{"-- header\n /* note */ PRAGMA main.[foreign_keys] ('false');", "PRAGMA foreign_keys = 1 -- restored"}, true, false},
		{[]string{"PRAGMA foreign_keys", "SELECT 'pragma foreign_keys=off'", "CREATE TRIGGER t AFTER INSERT ON a BEGIN SELECT 1; END"}, false, false},
		{[]string{"PRAGMA foreign_keys = OFF"}, false, true},
		{[]string{"PRAGMA foreign_keys = ON"}, false, true},
		{[]string{"SELECT 1", "PRAGMA foreign_keys=0", "PRAGMA foreign_keys=1"}, false, true},
		{[]string{"PRAGMA foreign_keys=0", "PRAGMA foreign_keys=1", "SELECT 1"}, false, true},
		{[]string{"PRAGMA foreign_keys=maybe"}, false, true},
		{[]string{"PRAGMA foreign_keys(off"}, false, true},
	} {
		got, err := sqliteRebuild(tt.sql)
		if got != tt.rebuild || (err != nil) != tt.invalid {
			t.Errorf("%q: %v %v", tt.sql, got, err)
		}
	}
}

// TestSQLiteRebuildCancellation restores the pooled connection independently of the request context.
func TestSQLiteRebuildCancellation(t *testing.T) {
	db := parentFixture(t, true)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err := db.WithContext(ctx).Connection(func(conn *session) error {
		return sqliteTransaction(conn, true, func() error {
			if err := conn.Exec("DROP TABLE parent").Error; err != nil {
				return err
			}
			cancel()
			return ctx.Err()
		})
	})
	if err == nil {
		t.Fatal("expected cancellation")
	}
	checkParentFixture(t, db, true)
}

// sqliteStatement provides an ordinary migration on either side of a rebuild.
type sqliteStatement string

// Up performs the statement under the normal connection settings.
func (q sqliteStatement) Up(s *schema.Editor) { s.SQL(string(q)) }

// Down leaves the fixture intact for inspecting history order.
func (sqliteStatement) Down(s *schema.Editor) { s.Noop() }

// TestSQLiteRebuildBetweenChanges keeps step limits across mode switches and
// verifies that ordinary writes still enforce foreign keys after a rebuild.
func TestSQLiteRebuildBetweenChanges(t *testing.T) {
	db := parentFixture(t, true)
	changes := []Change{
		Typed("app", "default", "before", "before.go", sqliteStatement("INSERT INTO parent VALUES (23)")),
		Typed("app", "default", "rebuild", "rebuild.go", rebuildParent{}),
		Typed("app", "default", "after", "after.go", sqliteStatement("INSERT INTO child VALUES (99,1234)")),
	}
	got, err := Run(t.Context(), db.conn, "sqlite", changes, Options{Step: 2})
	if err != nil || len(got) != 2 || got[0].Name != "before" || got[1].Name != "rebuild" {
		t.Fatal(got, err)
	}
	got, err = Run(t.Context(), db.conn, "sqlite", changes, Options{})
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "foreign key") || len(got) != 0 {
		t.Fatal(got, err)
	}
	checkParentFixture(t, db, true)
	got, err = Run(t.Context(), db.conn, "sqlite", changes, Options{Rollback: true, Step: 1})
	if err != nil || len(got) != 1 || got[0].Name != "rebuild" {
		t.Fatal(got, err)
	}
}

// TestConcurrentSQLiteRebuild checks that a competing writer sees the committed history.
func TestConcurrentSQLiteRebuild(t *testing.T) {
	db := parentFixture(t, true)
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(2)
	changes := []Change{Typed("app", "default", "rebuild", "rebuild.go", rebuildParent{})}
	start := make(chan struct{})
	type outcome struct {
		n   int
		err error
	}
	done := make(chan outcome, 2)
	for range 2 {
		go func() {
			<-start
			got, err := Run(t.Context(), db.conn, "sqlite", changes, Options{})
			done <- outcome{len(got), err}
		}()
	}
	close(start)
	var total int
	for range 2 {
		res := <-done
		if res.err != nil {
			t.Fatal(res.err)
		}
		total += res.n
	}
	if total != 1 {
		t.Fatalf("rebuild ran %d times", total)
	}
	checkParentFixture(t, db, true)
}

// TestSQLiteRebuildChecksNativePragma ensures an application table cannot mask a broken reference.
func TestSQLiteRebuildChecksNativePragma(t *testing.T) {
	db := parentFixture(t, true)
	if err := db.Exec(`CREATE TABLE pragma_foreign_key_check ("table" TEXT, parent TEXT)`).Error; err != nil {
		t.Fatal(err)
	}
	changes := []Change{Typed("app", "default", "rebuild", "rebuild.go", rebuildParent{omitParent: true})}
	got, err := Run(t.Context(), db.conn, "sqlite", changes, Options{})
	if err == nil || !strings.Contains(err.Error(), "foreign_key_check: child") || len(got) != 0 {
		t.Fatal(got, err)
	}
	checkParentFixture(t, db, true)
}

// sqliteRebuildStatement runs one data change with foreign key enforcement suspended.
type sqliteRebuildStatement struct{ sqliteStatement }

// Up uses the same enforcement boundary as a table-copy migration.
func (q sqliteRebuildStatement) Up(s *schema.Editor) {
	s.SQL("PRAGMA foreign_keys = OFF")
	q.sqliteStatement.Up(s)
	s.SQL("PRAGMA foreign_keys = ON")
}

// TestSQLiteRebuildChecksEveryDatabase verifies that a rebuild cannot commit orphaned rows outside main.
func TestSQLiteRebuildChecksEveryDatabase(t *testing.T) {
	for _, namespace := range []string{"temp", `archive?"2026`} {
		t.Run(namespace, func(t *testing.T) {
			db := parentFixture(t, true)
			prefix := quoteIdentifier(namespace) + "."
			if namespace != "temp" {
				if err := db.Exec("ATTACH ':memory:' AS " + quoteIdentifier(namespace)).Error; err != nil {
					t.Fatal(err)
				}
			}
			for _, stmt := range []string{
				"CREATE TABLE " + prefix + "accounts (id INTEGER PRIMARY KEY)",
				"CREATE TABLE " + prefix + "invoices (account_id INTEGER REFERENCES accounts(id))",
				"INSERT INTO " + prefix + "accounts VALUES (42)",
				"INSERT INTO " + prefix + "invoices VALUES (42)",
			} {
				if err := db.Exec(stmt).Error; err != nil {
					t.Fatal(err)
				}
			}
			change := sqliteRebuildStatement{sqliteStatement("DELETE FROM " + prefix + "accounts")}
			got, err := Run(t.Context(), db.conn, "sqlite", []Change{Typed("app", "default", "rebuild_accounts", "", change)}, Options{})
			if err == nil || !strings.Contains(err.Error(), "foreign_key_check") || !strings.Contains(err.Error(), namespace) || len(got) != 0 {
				t.Fatalf("rebuild returned %v, %v", got, err)
			}
			for query, want := range map[string]int{
				"SELECT count(*) FROM " + prefix + "accounts WHERE id=42": 1,
				"SELECT count(*) FROM main.migrations":                    0,
				"PRAGMA foreign_keys":                                     1,
			} {
				var got int
				if err := db.Raw(query).Row().Scan(&got); err != nil || got != want {
					t.Fatalf("%s returned %d, %v", query, got, err)
				}
			}
		})
	}
}

// TestSQLiteForeignKeyInspectionErrors keeps canceled and malformed checks distinct from a clean database.
func TestSQLiteForeignKeyInspectionErrors(t *testing.T) {
	db := parentFixture(t, true)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := checkSQLiteForeignKeys(db.WithContext(ctx)); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled inspection returned %v", err)
	}
	for _, ddl := range []string{
		"CREATE TEMP TABLE parent_without_key (id INTEGER)",
		"CREATE TEMP TABLE child_without_key (id INTEGER REFERENCES parent_without_key(id))",
	} {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := checkSQLiteForeignKeys(db); err == nil || !strings.Contains(err.Error(), "foreign_key_check in temp") || !strings.Contains(err.Error(), "foreign key mismatch") {
		t.Fatalf("malformed temporary foreign key returned %v", err)
	}
}

// countedMigration tracks editor invocations across SQLite transaction boundaries.
type countedMigration struct {
	schema.Migration
	upCalls, downCalls int
}

// Up records how often the runner asks for the forward plan.
func (m *countedMigration) Up(s *schema.Editor) {
	m.upCalls++
	m.Migration.Up(s)
}

// Down records how often the runner asks for the rollback plan.
func (m *countedMigration) Down(s *schema.Editor) {
	m.downCalls++
	m.Migration.Down(s)
}

// TestSQLiteCompilesOnceAcrossModeSwitches verifies both transitions in each direction.
func TestSQLiteCompilesOnceAcrossModeSwitches(t *testing.T) {
	db := parentFixture(t, true)
	steps := []*countedMigration{{Migration: sqliteStatement("SELECT 1")}, {Migration: rebuildParent{}}, {Migration: sqliteStatement("SELECT 1")}}
	var changes []Change
	for i, m := range steps {
		changes = append(changes, Typed("app", "default", fmt.Sprint(i), "", m))
	}
	for _, down := range []bool{false, true} {
		results, err := Run(t.Context(), db.conn, "sqlite", changes, Options{Rollback: down})
		if err != nil || len(results) != len(steps) {
			t.Fatal(results, err)
		}
	}
	for i, m := range steps {
		if m.upCalls != 1 || m.downCalls != 1 {
			t.Errorf("migration %d: Up called %d times, Down called %d times", i, m.upCalls, m.downCalls)
		}
	}
}

// sqliteIndexDrop exercises an ordinary drop inside the SQLite rebuild transaction.
type sqliteIndexDrop struct{ table string }

// Up defers ownership resolution until the transaction that actually executes the drop.
func (m sqliteIndexDrop) Up(s *schema.Editor) {
	s.SQL("PRAGMA foreign_keys = OFF")
	s.SQL("SELECT 1")
	s.DropIndex(m.table, "idx_account")
	s.SQL("PRAGMA foreign_keys = ON")
}

// Down keeps the fixture independent of database-specific index creation syntax.
func (m sqliteIndexDrop) Down(s *schema.Editor) { s.Noop() }

// TestSQLiteDropIndexUsesOwningTable verifies temp precedence, attached aliases, and history on error.
func TestSQLiteDropIndexUsesOwningTable(t *testing.T) {
	db := parentFixture(t, true)
	for _, stmt := range []string{
		"CREATE TEMP TABLE unrelated(account_id INT)",
		"CREATE INDEX temp.idx_account ON unrelated(account_id)",
		`ATTACH ':memory:' AS "shop?""db"`,
		`CREATE TABLE "shop?""db".Invoices(account_id INT)`,
		`CREATE INDEX "shop?""db".idx_account ON Invoices(account_id)`,
		"CREATE TABLE another_table(account_id INT)",
		"CREATE TABLE local_owner(account_id INT)",
		"CREATE INDEX main.idx_account ON local_owner(account_id)",
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}
	m := Typed("app", "default", "drop_index", "", sqliteIndexDrop{table: "invoices"})
	preview, err := Run(t.Context(), db.conn, "sqlite", []Change{m}, Options{Preview: true})
	if err != nil || len(preview) != 1 || len(preview[0].Statements) != 4 || preview[0].Statements[2] != `DROP INDEX "shop?""db"."idx_account"` {
		t.Fatal(preview, err)
	}
	// The caller may already hold the pool's only connection or an open transaction.
	for _, pinned := range []func(func(*session) error) error{db.Connection, func(fn func(*session) error) error { return db.Transaction(fn) }} {
		err := pinned(func(conn *session) error {
			_, err := Run(t.Context(), conn.conn, "sqlite", []Change{m}, Options{Preview: true})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Run(t.Context(), db.conn, "sqlite", []Change{m}, Options{}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		catalog string
		want    int
	}{
		{"main.sqlite_schema", 1}, {"temp.sqlite_schema", 1}, {`"shop?""db".sqlite_schema`, 0},
	} {
		var got int
		err := db.Raw("SELECT count(*) FROM " + tc.catalog + " WHERE name='idx_account'").Row().Scan(&got)
		if err != nil || got != tc.want {
			t.Fatal(tc.catalog, got, err)
		}
	}
	for _, table := range []string{"another_table", "missing_table"} {
		bad := Typed("app", "default", "wrong_owner", "", sqliteIndexDrop{table: table})
		if _, err := Run(t.Context(), db.conn, "sqlite", []Change{m, bad}, Options{}); err == nil {
			t.Fatalf("accepted drop on %s", table)
		}
	}
	var rows int
	if err := db.Raw("SELECT count(*) FROM migrations WHERE name='wrong_owner'").Row().Scan(&rows); err != nil || rows != 0 {
		t.Fatal(rows, err)
	}
}

// TestSQLiteHistoryUsesMain keeps a temporary staging table from shadowing durable migration history.
func TestSQLiteHistoryUsesMain(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprintf("legacy=%t", legacy), func(t *testing.T) {
			db := parentFixture(t, true)
			if legacy {
				if err := db.Exec("CREATE TABLE main.migrations (id INTEGER PRIMARY KEY, name TEXT UNIQUE, applied_at DATETIME)").Error; err != nil {
					t.Fatal(err)
				}
			}
			if err := db.Exec("CREATE TABLE pragma_table_info (payload TEXT)").Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Exec("CREATE TEMP TABLE migrations (payload TEXT)").Error; err != nil {
				t.Fatal(err)
			}
			change := []Change{Typed("app", "default", "record_parent", "", sqliteStatement("INSERT INTO parent VALUES (23)"))}
			for _, tc := range []struct {
				options Options
				count   int
			}{
				{Options{Preview: true}, 1},
				{Options{}, 1},
				{Options{Preview: true}, 0},
				{Options{}, 0},
				{Options{Rollback: true}, 1},
			} {
				got, err := Run(t.Context(), db.conn, "sqlite", change, tc.options)
				if err != nil || len(got) != tc.count {
					t.Fatalf("Run(%+v) returned %v, %v", tc.options, got, err)
				}
			}
			var rows int
			if err := db.Raw("SELECT count(*) FROM main.migrations").Row().Scan(&rows); err != nil || rows != 0 {
				t.Fatal(rows, err)
			}
			var columns []struct{ Name string }
			if err := db.Raw("PRAGMA temp.table_info(migrations)").Scan(&columns).Error; err != nil || len(columns) != 1 || columns[0].Name != "payload" {
				t.Fatal(columns, err)
			}
		})
	}
}
