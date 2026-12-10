//go:build integration_migrations

package integration_test

import (
	"strings"
	"testing"

	"github.com/goforj/goforj/migrate"
	"github.com/goforj/goforj/schema"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// testPostgresConcurrentIndex exercises the commit gap on both sides of the migration history row.
func testPostgresConcurrentIndex(t *testing.T, shared *gorm.DB) {
	t.Helper()
	// Keep this two-schema search path stable for the lifetime of its prepared statements.
	if err := shared.Exec("CREATE SCHEMA online_case").Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := shared.Exec("DROP SCHEMA online_case CASCADE").Error; err != nil {
			t.Error(err)
		}
	})
	if err := shared.Exec("CREATE SCHEMA online_store").Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := shared.Exec("DROP SCHEMA online_store CASCADE").Error; err != nil {
			t.Error(err)
		}
	})
	dsn := shared.Dialector.(*postgres.Dialector).DSN + "&search_path=online_case,online_store&quote_all_identifiers=on"
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	exec := func(sql string) {
		t.Helper()
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	count := func(query string, want int) {
		t.Helper()
		var got int
		if err := db.Raw(query).Row().Scan(&got); err != nil || got != want {
			t.Fatalf("%s: got %d, want %d, error %v", query, got, want, err)
		}
	}
	const history = "SELECT COUNT(*) FROM migrations WHERE name='concurrent_index'"
	const valid = "SELECT COUNT(*) FROM pg_index WHERE indexrelid=to_regclass('online_store.online_idx') AND indisvalid"
	changes := []migrate.Change{change{"concurrent_index",
		func(s *schema.Editor) {
			s.UniqueIndex("online_orders", "online_idx", "Customer", "sequence").Concurrently()
		},
		func(s *schema.Editor) { s.DropIndex("online_orders", "online_idx").Concurrently() },
	}.registered()}
	run := func(opts migrate.Options, wantErr string) []migrate.Result {
		t.Helper()
		results, err := migrate.Run(t.Context(), db, changes, opts)
		if wantErr == "" && err != nil || wantErr != "" && (err == nil || !strings.Contains(err.Error(), wantErr)) {
			t.Fatalf("run %+v: results %v, %v, want error containing %q", opts, results, err, wantErr)
		}
		return results
	}
	up, down := migrate.Options{}, migrate.Options{Rollback: true}
	exec("CREATE TABLE online_store.migrations (id BIGSERIAL PRIMARY KEY, name TEXT NOT NULL UNIQUE, applied_at TIMESTAMPTZ)")
	exec(`CREATE TABLE online_store.online_orders ("Customer" int, sequence int)`)
	t.Cleanup(func() { exec("DROP TABLE online_orders") })
	preview := run(migrate.Options{Preview: true}, "")
	if len(preview) != 1 || len(preview[0].Statements) != 1 || !strings.Contains(preview[0].Statements[0], "CREATE UNIQUE INDEX CONCURRENTLY") {
		t.Fatal(preview)
	}
	count(valid, 0)
	futureDrop := change{"drop_future", func(s *schema.Editor) { s.DropIndex("future_table", "future_idx").Concurrently() }, nil}
	future, err := migrate.Run(t.Context(), db, []migrate.Change{futureDrop.registered()}, migrate.Options{Preview: true})
	if err != nil || len(future) != 1 || future[0].Statements[0] != `DROP INDEX CONCURRENTLY "future_idx"` {
		t.Fatal(future, err)
	}
	// Upgrade the historical table in place before injecting an interrupted history write.
	if _, err := migrate.Run(t.Context(), db, nil, up); err != nil {
		t.Fatal(err)
	}
	count("SELECT COUNT(*) FROM pg_class WHERE oid=to_regclass('online_case.migrations')", 0)
	exec("CREATE FUNCTION skip_online_history() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN RETURN NULL; END'")
	t.Cleanup(func() { exec("DROP FUNCTION skip_online_history() CASCADE") })
	exec("CREATE TRIGGER skip_online_insert BEFORE INSERT ON migrations FOR EACH ROW EXECUTE FUNCTION skip_online_history()")
	run(up, "affected 0 rows")
	count(valid, 1)
	count(history, 0)
	exec("DROP TRIGGER skip_online_insert ON migrations")
	run(up, "")
	count(history, 1)

	// An unqualified DROP would remove the other App's index.
	exec("CREATE TABLE online_case.unrelated (id int)")
	exec("CREATE INDEX online_idx ON online_case.unrelated (id)")
	preview = run(migrate.Options{Preview: true, Rollback: true}, "")
	if len(preview) != 1 || preview[0].Statements[0] != `DROP INDEX CONCURRENTLY "online_store"."online_idx"` {
		t.Fatal(preview)
	}
	exec("CREATE TRIGGER skip_online_delete BEFORE DELETE ON migrations FOR EACH ROW EXECUTE FUNCTION skip_online_history()")
	run(down, "history entry disappeared")
	count(valid, 0)
	count(history, 1)
	exec("DROP TRIGGER skip_online_delete ON migrations")
	run(down, "")
	count(history, 0)
	count("SELECT COUNT(*) FROM pg_index WHERE indexrelid=to_regclass('online_case.online_idx')", 1)

	// Ordinary drops must resolve the same owning table, including after earlier operations in a direction.
	ordinary := change{"ordinary_index", func(s *schema.Editor) {
		s.Index("online_orders", "online_idx", "sequence")
	}, func(s *schema.Editor) {
		s.SQL("SELECT 1")
		s.DropIndex("online_orders", "online_idx")
	}}
	online := changes
	changes = []migrate.Change{ordinary.registered()}
	run(up, "")
	preview = run(migrate.Options{Preview: true, Rollback: true}, "")
	if len(preview) != 1 || len(preview[0].Statements) != 2 || preview[0].Statements[1] != `DROP INDEX "online_store"."online_idx"` {
		t.Fatal(preview)
	}
	run(down, "")
	count(valid, 0)
	count("SELECT COUNT(*) FROM pg_index WHERE indexrelid=to_regclass('online_case.online_idx')", 1)
	exec("CREATE TABLE online_store.other_table (id int)")
	exec("CREATE INDEX online_idx ON online_store.other_table (id)")
	changes = []migrate.Change{change{"wrong_owner", func(s *schema.Editor) { s.DropIndex("online_orders", "online_idx") }, nil}.registered()}
	run(up, "does not belong")
	count("SELECT COUNT(*) FROM pg_index WHERE indexrelid=to_regclass('online_store.online_idx')", 1)
	count("SELECT COUNT(*) FROM migrations WHERE name='wrong_owner'", 0)
	exec("DROP TABLE online_store.other_table")
	changes = online

	for _, definition := range []string{
		`CREATE INDEX online_idx ON online_orders ("Customer",sequence)`,
		`CREATE UNIQUE INDEX online_idx ON online_orders (sequence,"Customer")`,
		`CREATE UNIQUE INDEX online_idx ON online_orders ("Customer",sequence) WHERE sequence > 0`,
	} {
		exec(definition)
		run(up, "differs")
		count(history, 0)
		exec("DROP INDEX online_store.online_idx")
	}
	exec(`ALTER TABLE online_orders ADD CONSTRAINT online_idx UNIQUE ("Customer",sequence)`)
	run(up, "differs")
	exec("ALTER TABLE online_orders DROP CONSTRAINT online_idx")
	exec("CREATE TABLE online_store.online_idx(id int)")
	run(up, "already names an object")
	exec("DROP TABLE online_store.online_idx")

	exec(`INSERT INTO online_orders VALUES (1,1), (1,1)`)
	run(up, "could not create unique index")
	count(valid, 0)
	run(up, "invalid or unfinished")
	count(history, 0)
	exec("DROP INDEX CONCURRENTLY online_store.online_idx")
	exec("TRUNCATE online_orders")
	run(up, "")
	run(down, "")
	count(history, 0)
	exec("ALTER TABLE online_orders RENAME TO archived_orders")
	run(up, "inspect index")
	exec("ALTER TABLE archived_orders RENAME TO online_orders")
}
