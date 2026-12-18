//go:build integration_migrations

package integration_test

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"goforj.dev/migrate"
	"goforj.dev/schema"
	_ "goforj.dev/sqlite"
	"goforj.dev/templates/migrations/builtin"
)

// change binds the normal editor API to a stable test history entry.
type change struct {
	id       string
	up, down func(*schema.Editor)
}

// Up supplies the forward steps from each test case.
func (c change) Up(s *schema.Editor) { c.up(s) }

// Down supplies the reverse steps from each test case.
func (c change) Down(s *schema.Editor) { c.down(s) }

// registered uses the same typed adapter compiled into generated Apps.
func (c change) registered() migrate.Change {
	return migrate.Typed("app", "default", c.id, c.id+".go", c)
}

// TestMigrationContract exercises the same behavior against every engine in CI.
func TestMigrationContract(t *testing.T) {
	for _, engine := range []string{"sqlite", "postgres", "mysql", "mariadb"} {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			db := openMigrationDatabase(t, engine)
			testMigrationContract(t, engine, db)
		})
	}
}

// openMigrationDatabase owns the engine for the entire suite, including all forward and rollback cases.
func openMigrationDatabase(t *testing.T, engine string) *session {
	t.Helper()
	var driver, dsn string
	if engine == "sqlite" {
		driver, dsn = "goforj-sqlite", filepath.Join(t.TempDir(), "app.sqlite")+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)"
	} else {
		image, port := "mysql:8.4", "3306/tcp"
		env := map[string]string{"MYSQL_DATABASE": "app", "MYSQL_USER": "app", "MYSQL_PASSWORD": "local", "MYSQL_ROOT_PASSWORD": "localroot"}
		switch engine {
		case "mariadb":
			image = "mariadb:11.8"
		case "postgres":
			image, port = "postgres:16-alpine", "5432/tcp"
			env = map[string]string{"POSTGRES_DB": "app", "POSTGRES_USER": "app", "POSTGRES_PASSWORD": "local"}
		}
		var command []string
		if engine != "postgres" {
			command = []string{"--log-bin-trust-function-creators=1"}
		}
		container, err := testcontainers.GenericContainer(t.Context(), testcontainers.GenericContainerRequest{
			ContainerRequest: testcontainers.ContainerRequest{Image: image, Cmd: command, ExposedPorts: []string{port}, Env: env,
				WaitingFor: wait.ForListeningPort(port).WithStartupTimeout(90 * time.Second)},
			Started: true,
		})
		testcontainers.CleanupContainer(t, container)
		if err != nil {
			t.Fatal(err)
		}
		address, err := container.PortEndpoint(t.Context(), port, "")
		if err != nil {
			t.Fatal(err)
		}
		if engine == "postgres" {
			driver, dsn = "pgx", "postgres://app:local@"+address+"/app?sslmode=disable"
		} else {
			driver, dsn = "mysql", "app:local@tcp("+address+")/app?parseTime=true"
		}
	}
	var db *session
	var err error
	for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline); {
		db, err = openTestSQL(driver, dsn)
		if err == nil {
			break
		}
		time.Sleep(time.Second)
	}
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	return db
}

// testMigrationContract exercises the editor and migration history over one shared database connection pool.
func testMigrationContract(t *testing.T, engine string, db *session) {
	t.Helper()
	exec := func(t *testing.T, sql string) {
		t.Helper()
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	count := func(t *testing.T, sql string, want int) {
		t.Helper()
		var got int
		if err := db.Raw(sql).Scan(&got).Error; err != nil || got != want {
			t.Fatalf("%s = %d, want %d: %v", sql, got, want, err)
		}
	}
	run := func(t *testing.T, changes []migrate.Change, opts migrate.Options) []migrate.Result {
		t.Helper()
		r, err := migrate.Run(t.Context(), db.conn, db.dialect, changes, opts)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	t.Run("auth", func(t *testing.T) {
		var changes []migrate.Change
		for i, m := range []schema.Migration{migrations.CreateUsers{}, migrations.CreateAuthSessions{}, migrations.CreateAuthPasswordResets{}, migrations.CreateAuthLoginAttempts{}, migrations.CreateAuthEmailVerifications{}, migrations.CreateAuthIdentities{}, migrations.CreateAuthOauthStates{}} {
			changes = append(changes, migrate.Typed("app", "default", fmt.Sprintf("auth_%d", i+1), "auth.go", m))
		}
		if preview := run(t, changes, migrate.Options{Preview: true}); len(preview) != 7 || len(preview[0].Statements) < 1 || db.Migrator().HasTable("migrations") || db.Migrator().HasTable("migration_attempts") {
			t.Fatalf("preview mutated schema or lost SQL: %v", preview)
		}
		if got := len(run(t, changes, migrate.Options{})); got != 7 {
			t.Fatalf("applied %d", got)
		}
		exec(t, "INSERT INTO users (username,email,password_hash) VALUES ('a','a@example.test','x')")
		exec(t, "INSERT INTO auth_sessions (id,user_id,refresh_token_hash,expires_at) VALUES ('s',1,'hash','2030-01-01')")
		exec(t, "DELETE FROM users WHERE id=1")
		count(t, "SELECT COUNT(*) FROM auth_sessions", 0)
		if got := len(run(t, changes, migrate.Options{})); got != 0 {
			t.Fatalf("reapplied %d", got)
		}
		run(t, changes, migrate.Options{Rollback: true})
		if db.Migrator().HasTable("users") {
			t.Fatal("users survived rollback")
		}
		run(t, changes, migrate.Options{})
		run(t, changes, migrate.Options{Rollback: true})
	})
	t.Run("caller_connection", func(t *testing.T) {
		edit := change{"read_staging", func(s *schema.Editor) { s.SQL("INSERT INTO migration_staging VALUES (23)") }, func(s *schema.Editor) { s.Noop() }}
		group := []migrate.Change{edit.registered()}
		err := db.Connection(func(conn *session) error {
			if err := conn.Exec("CREATE TEMPORARY TABLE migration_staging (id INTEGER)").Error; err != nil {
				return err
			}
			if _, err := migrate.Run(t.Context(), conn.conn, conn.dialect, group, migrate.Options{}); err != nil {
				return err
			}
			return conn.Exec("DROP TABLE migration_staging").Error
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Transaction(func(tx *session) error {
			_, err := migrate.Run(t.Context(), tx.conn, tx.dialect, group, migrate.Options{Rollback: true})
			if err == nil || !strings.Contains(err.Error(), "outside the caller's transaction") {
				return fmt.Errorf("rollback inside a caller transaction returned %v", err)
			}
			preview, err := migrate.Run(t.Context(), tx.conn, tx.dialect, group, migrate.Options{Preview: true, Rollback: true})
			if err == nil && len(preview) != 1 {
				return fmt.Errorf("expected one rollback in preview, got %v", preview)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		run(t, group, migrate.Options{Rollback: true})
	})
	t.Run("demo", func(t *testing.T) {
		var demo []migrate.Change
		for i, migration := range []schema.Migration{
			migrations.MonitorsTable{},
			migrations.MonitorChecksTable{},
			migrations.IncidentsTable{},
			migrations.SeedMonitors{},
			migrations.StableDefaults{},
			migrations.EnablePushMonitor{},
			migrations.MonitorTargetColumns{},
			migrations.AppSettingsTable{},
			migrations.NotificationChannelsTable{},
			migrations.MonitorNotificationChannels{},
			migrations.NotificationChannelUniqueness{},
			migrations.MonitorAlertPolicyColumns{},
			migrations.UniqueOpenIncident{},
			migrations.AlertDispatchEvents{},
			migrations.MonitorCheckRollups{},
			migrations.MonitorTimeoutSanity{},
			migrations.MonitorMaintenanceWindows{},
		} {
			demo = append(demo, migrate.Typed("app", "default", fmt.Sprintf("demo_%02d", i+1), "demo.go", migration))
		}
		for range 2 {
			if got := len(run(t, demo, migrate.Options{})); got != len(demo) {
				t.Fatalf("applied %d demo migrations", got)
			}
			count(t, "SELECT COUNT(*) FROM monitors", 16)
			exec(t, "UPDATE monitors SET circuit_open_until='2040-01-01 00:00:00'")
			if got := len(run(t, demo, migrate.Options{Rollback: true})); got != len(demo) {
				t.Fatalf("rolled back %d demo migrations", got)
			}
			if db.Migrator().HasTable("monitors") {
				t.Fatal("demo monitors survived rollback")
			}
		}
	})
	t.Run("historical_stream", func(t *testing.T) {
		noop := func(s *schema.Editor) { s.Noop() }
		first := change{"later_filename", noop, noop}.registered()
		late := change{"earlier_filename", noop, noop}.registered()
		other := migrate.Typed("billing", "default", "earlier_filename", "billing.go", change{"", noop, noop})
		skip := migrate.Typed("app", "default", "other_engine", "other.go", driverChange{change{"", noop, noop}, "unused"})
		changes := []migrate.Change{late, first, skip}
		run(t, []migrate.Change{first}, migrate.Options{})
		if rows := run(t, changes, migrate.Options{}); len(rows) != 1 || rows[0].Name != "earlier_filename" || len(rows[0].Statements) != 0 {
			t.Fatalf("late application %v", rows)
		}
		for _, opts := range []migrate.Options{{Preview: true}, {}, {Rollback: true, Step: 1}} {
			for _, tc := range []struct {
				changes []migrate.Change
				want    string
			}{{[]migrate.Change{other}, "recorded for app/default"}, {[]migrate.Change{first}, "is missing"}, {nil, "is missing"}} {
				if _, err := migrate.Run(t.Context(), db.conn, db.dialect, tc.changes, opts); err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("%+v: %v", opts, err)
				}
			}
		}
		count(t, "SELECT COUNT(*) FROM migrations", 2)
		if rows := run(t, changes, migrate.Options{Rollback: true, Step: 1}); len(rows) != 1 || rows[0].Name != "earlier_filename" {
			t.Fatalf("wrong rollback %v", rows)
		}
		run(t, changes, migrate.Options{Rollback: true})
		count(t, "SELECT COUNT(*) FROM migrations", 0)
		selected := driverChange{change{"", noop, noop}, db.dialect}
		if rows := run(t, []migrate.Change{migrate.Typed("billing", "default", "driver_specific", "driver.go", selected)}, migrate.Options{}); len(rows) != 1 {
			t.Fatalf("eligible driver skipped: %v", rows)
		}
		if _, err := migrate.Run(t.Context(), db.conn, db.dialect, nil, migrate.Options{Stream: migrate.Stream{App: "billing"}, Preview: true}); err == nil {
			t.Fatal("empty named catalog hid history")
		}
		if _, err := migrate.Run(t.Context(), db.conn, db.dialect, []migrate.Change{first, other}, migrate.Options{Preview: true}); err == nil {
			t.Fatal("mixed streams accepted")
		}
		if _, err := migrate.Run(t.Context(), db.conn, db.dialect, []migrate.Change{first, first}, migrate.Options{Preview: true}); err == nil {
			t.Fatal("duplicate name accepted")
		}
		run(t, []migrate.Change{migrate.Typed("billing", "default", "driver_specific", "driver.go", selected)}, migrate.Options{Rollback: true})
	})
	t.Run("concurrent_apply", func(t *testing.T) {
		exec(t, "CREATE TABLE invoices (id INTEGER PRIMARY KEY)")
		exec(t, "INSERT INTO invoices VALUES (1)")
		edit := change{"invoice_status", func(s *schema.Editor) {
			s.AddColumn("invoices", schema.String("status", 32).Default("customer's"))
			s.Index("invoices", "idx_invoice_status", "status")
			s.SQL("UPDATE invoices SET status='paid;in full' WHERE id=1")
		}, func(s *schema.Editor) {
			s.DropIndex("invoices", "idx_invoice_status")
			s.DropColumn("invoices", "status")
		}}
		group := []migrate.Change{edit.registered()}
		run(t, group, migrate.Options{})
		count(t, "SELECT COUNT(*) FROM invoices WHERE status='paid;in full'", 1)
		exec(t, "INSERT INTO invoices (id) VALUES (2)")
		count(t, "SELECT COUNT(*) FROM invoices WHERE status='customer''s'", 1)
		run(t, group, migrate.Options{Rollback: true, Step: 1})
		count(t, "SELECT COUNT(*) FROM invoices", 2)
		if db.Migrator().HasColumn("invoices", "status") {
			t.Fatal("status survived rollback")
		}
		var wg sync.WaitGroup
		errs := make(chan error, 2)
		applied := make(chan int, 2)
		for range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				r, e := migrate.Run(context.Background(), db.conn, db.dialect, group, migrate.Options{})
				errs <- e
				applied <- len(r)
			}()
		}
		wg.Wait()
		for range 2 {
			if e := <-errs; e != nil {
				t.Fatal(e)
			}
		}
		if n := <-applied + <-applied; n != 1 {
			t.Fatalf("concurrent migration applied %d times", n)
		}
		run(t, group, migrate.Options{Rollback: true})
	})
	t.Run("open_incident_constraint", func(t *testing.T) {
		exec(t, "CREATE TABLE incidents (monitor_id INTEGER NOT NULL,resolved_at TIMESTAMP NULL)")
		incident := migrations.UniqueOpenIncident{}
		guard := []migrate.Change{migrate.Typed("app", "default", "incident_guard", "incident.go", incident)}
		run(t, guard, migrate.Options{})
		exec(t, "INSERT INTO incidents (monitor_id,resolved_at) VALUES (1,NULL)")
		if db.Exec("INSERT INTO incidents (monitor_id,resolved_at) VALUES (1,NULL)").Error == nil {
			t.Fatal("duplicate open incident accepted")
		}
		exec(t, "UPDATE incidents SET resolved_at=CURRENT_TIMESTAMP")
		exec(t, "INSERT INTO incidents (monitor_id,resolved_at) VALUES (1,NULL)")
		run(t, guard, migrate.Options{Rollback: true})
		run(t, guard, migrate.Options{})
		run(t, guard, migrate.Options{Rollback: true})
	})
	t.Run("failed_history_write", func(t *testing.T) {
		// Reject the history write after successful DDL to exercise the bookkeeping boundary.
		switch db.dialect {
		case "sqlite":
			exec(t, "CREATE TRIGGER reject_history BEFORE INSERT ON migrations BEGIN SELECT RAISE(ABORT,'history rejected'); END")
		case "postgres":
			exec(t, "CREATE FUNCTION reject_history() RETURNS TRIGGER LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'history rejected'; END $$")
			exec(t, "CREATE TRIGGER reject_history BEFORE INSERT ON migrations FOR EACH ROW EXECUTE FUNCTION reject_history()")
		default:
			exec(t, "CREATE TRIGGER reject_history BEFORE INSERT ON migrations FOR EACH ROW SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='history rejected'")
		}
		history := []migrate.Change{change{"history_failure", func(s *schema.Editor) { s.CreateTable("history_probe", schema.ID("id")) }, nil}.registered()}
		if _, err := migrate.Run(t.Context(), db.conn, db.dialect, history, migrate.Options{}); err == nil || !strings.Contains(err.Error(), "history rejected") {
			t.Fatalf("history failure = %v", err)
		}
		if db.dialect == "postgres" {
			exec(t, "DROP TRIGGER reject_history ON migrations")
			exec(t, "DROP FUNCTION reject_history()")
		} else {
			exec(t, "DROP TRIGGER reject_history")
		}
		implicit := engine == "mysql" || engine == "mariadb"
		count(t, "SELECT COUNT(*) FROM migrations WHERE name='history_failure'", 0)
		if db.Migrator().HasTable("history_probe") != implicit {
			t.Fatal("history failure left inconsistent DDL")
		}
		if implicit {
			exec(t, "DROP TABLE history_probe")
			exec(t, "DELETE FROM migration_attempts WHERE name='history_failure'")
		}
	})
	if engine == "sqlite" || engine == "postgres" {
		t.Run("ignored_history_insert", func(t *testing.T) {
			if engine == "postgres" {
				exec(t, "CREATE FUNCTION skip_history() RETURNS TRIGGER LANGUAGE plpgsql AS 'BEGIN RETURN NULL; END'")
				exec(t, "CREATE TRIGGER skip_history BEFORE INSERT ON migrations FOR EACH ROW EXECUTE FUNCTION skip_history()")
				t.Cleanup(func() { exec(t, "DROP TRIGGER skip_history ON migrations"); exec(t, "DROP FUNCTION skip_history()") })
			} else {
				exec(t, "CREATE TRIGGER skip_history BEFORE INSERT ON migrations BEGIN SELECT RAISE(IGNORE); END")
				t.Cleanup(func() { exec(t, "DROP TRIGGER skip_history") })
			}
			edit := change{"ignored_history", func(s *schema.Editor) { s.CreateTable("ignored_probe", schema.ID("id")) }, nil}
			got, err := migrate.Run(t.Context(), db.conn, db.dialect, []migrate.Change{edit.registered()}, migrate.Options{})
			if err == nil || !strings.Contains(err.Error(), "history insert for app/default/ignored_history affected 0 rows") || len(got) != 0 || db.Migrator().HasTable("ignored_probe") {
				t.Fatalf("skipped history insert: results=%v, error=%v", got, err)
			}
			count(t, "SELECT COUNT(*) FROM migrations WHERE name='ignored_history'", 0)
		})
	}
	if engine == "postgres" {
		t.Run("concurrent_index", func(t *testing.T) { testPostgresConcurrentIndex(t, db) })
		t.Run("postgres_escape_modes", func(t *testing.T) {
			const literal = `path\new\it's`
			for _, mode := range []string{"on", "off"} {
				err := db.Transaction(func(tx *session) error {
					if err := tx.Exec("SET LOCAL standard_conforming_strings = " + mode).Error; err != nil {
						return err
					}
					stmts, err := schema.Statements("postgres", func(s *schema.Editor) { s.CreateTable("escape_probe", schema.Text("value").Default(literal)) })
					if err != nil {
						return err
					}
					if err := tx.Exec(stmts[0]).Error; err != nil {
						return err
					}
					var stored string
					if err := tx.Raw("INSERT INTO escape_probe DEFAULT VALUES RETURNING value").Row().Scan(&stored); err != nil {
						return err
					}
					if stored != literal {
						return fmt.Errorf("standard_conforming_strings=%s: got %q, want %q", mode, stored, literal)
					}
					return tx.Exec("DROP TABLE escape_probe").Error
				})
				if err != nil {
					t.Fatal(err)
				}
			}
		})
	}
	if engine != "sqlite" {
		t.Run("named_constraints", func(t *testing.T) { testNamedConstraints(t, engine, db) })
	}
	t.Run("literal_defaults", func(t *testing.T) {
		// Exercise defaults whose encoding differs with MySQL string escaping modes.
		literals := change{"literal_defaults", func(s *schema.Editor) {
			s.CreateTable("literal_defaults", schema.ID("id"), schema.Text("text_value").Default("a\\b'c"), schema.String("limited", 30).Default("a\\b'c"))
		}, func(s *schema.Editor) { s.DropTable("literal_defaults") }}
		run(t, []migrate.Change{literals.registered()}, migrate.Options{})
		exec(t, "INSERT INTO literal_defaults (id) VALUES (1)")
		var values struct{ TextValue, Limited string }
		if err := db.Table("literal_defaults").Take(&values).Error; err != nil || values.TextValue != "a\\b'c" || values.Limited != values.TextValue {
			t.Fatal(values, err)
		}
		run(t, []migrate.Change{literals.registered()}, migrate.Options{Rollback: true})
	})
	t.Run("partial_ddl_failure", func(t *testing.T) {
		broken := []migrate.Change{change{"broken", func(s *schema.Editor) {
			s.CreateTable("partial_change", schema.Integer("n"))
			s.SQL("INSERT INTO absent_table VALUES (1)")
		}, nil}.registered()}
		_, err := migrate.Run(t.Context(), db.conn, db.dialect, broken, migrate.Options{})
		if err == nil || !strings.Contains(err.Error(), "statement 2 of 2") {
			t.Fatalf("failure position: %v", err)
		}
		count(t, "SELECT COUNT(*) FROM migrations WHERE name='broken'", 0)
		partial := engine == "mysql" || engine == "mariadb"
		if db.Migrator().HasTable("partial_change") != partial {
			t.Fatal("unexpected DDL recovery state")
		}
		if partial {
			for _, options := range []migrate.Options{{}, {Preview: true}, {Preview: true, Rollback: true}} {
				_, err = migrate.Run(t.Context(), db.conn, db.dialect, broken, options)
				if err == nil || !strings.Contains(err.Error(), "migration_attempts") {
					t.Fatalf("unfinished migration with options %+v: %v", options, err)
				}
			}
		}
	})
}

// driverChange scopes historical entries that shipped SQL for specific engines.
type driverChange struct {
	change
	driver string
}

// AppliesTo preserves the original engine-specific set of history names.
func (c driverChange) AppliesTo(dialect string) bool { return dialect == c.driver }
