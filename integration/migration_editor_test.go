//go:build integration_migrations

package integration_test

import (
	"context"
	"errors"
	"fmt"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/goforj/goforj/migrate"
	"github.com/goforj/goforj/schema"
	"github.com/goforj/goforj/templates/migrations/builtin"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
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
func openMigrationDatabase(t *testing.T, engine string) *gorm.DB {
	t.Helper()
	var driver gorm.Dialector
	if engine == "sqlite" {
		driver = sqlite.Open(filepath.Join(t.TempDir(), "app.sqlite") + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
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
		container, err := testcontainers.GenericContainer(t.Context(), testcontainers.GenericContainerRequest{
			ContainerRequest: testcontainers.ContainerRequest{Image: image, ExposedPorts: []string{port}, Env: env,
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
			driver = postgres.Open("postgres://app:local@" + address + "/app?sslmode=disable")
		} else {
			driver = mysql.New(mysql.Config{DSN: "app:local@tcp(" + address + ")/app?parseTime=true", DisableWithReturning: true})
		}
	}
	var db *gorm.DB
	var err error
	for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline); {
		db, err = gorm.Open(driver, &gorm.Config{SkipDefaultTransaction: true})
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
func testMigrationContract(t *testing.T, engine string, db *gorm.DB) {
	t.Helper()
	ctx := t.Context()
	exec := func(sql string) {
		t.Helper()
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	count := func(sql string, want int) {
		t.Helper()
		var got int
		if err := db.Raw(sql).Scan(&got).Error; err != nil || got != want {
			t.Fatalf("%s = %d, want %d: %v", sql, got, want, err)
		}
	}
	run := func(changes []migrate.Change, opts migrate.Options) []migrate.Result {
		t.Helper()
		r, err := migrate.Run(ctx, db, changes, opts)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	var changes []migrate.Change
	for i, m := range []schema.Migration{migrations.CreateUsers{}, migrations.CreateAuthSessions{}, migrations.CreateAuthPasswordResets{}, migrations.CreateAuthLoginAttempts{}, migrations.CreateAuthEmailVerifications{}, migrations.CreateAuthIdentities{}, migrations.CreateAuthOauthStates{}} {
		changes = append(changes, migrate.Typed("app", "default", fmt.Sprintf("auth_%d", i+1), "auth.go", m))
	}
	if preview := run(changes, migrate.Options{Preview: true}); len(preview) != 7 || len(preview[0].Statements) < 1 || db.Migrator().HasTable("migrations") {
		t.Fatalf("preview mutated schema or lost SQL: %v", preview)
	}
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
		if got := len(run(demo, migrate.Options{})); got != len(demo) {
			t.Fatalf("applied %d demo migrations", got)
		}
		count("SELECT COUNT(*) FROM monitors", 16)
		if got := len(run(demo, migrate.Options{Rollback: true})); got != len(demo) {
			t.Fatalf("rolled back %d demo migrations", got)
		}
		if db.Migrator().HasTable("monitors") {
			t.Fatal("demo monitors survived rollback")
		}
	}
	if got := len(run(changes, migrate.Options{})); got != 7 {
		t.Fatalf("applied %d", got)
	}
	exec("INSERT INTO users (username,email,password_hash) VALUES ('a','a@example.test','x')")
	exec("INSERT INTO auth_sessions (id,user_id,refresh_token_hash,expires_at) VALUES ('s',1,'hash','2030-01-01')")
	exec("DELETE FROM users WHERE id=1")
	count("SELECT COUNT(*) FROM auth_sessions", 0)
	if got := len(run(changes, migrate.Options{})); got != 0 {
		t.Fatalf("reapplied %d", got)
	}
	run(changes, migrate.Options{Rollback: true})
	if db.Migrator().HasTable("users") {
		t.Fatal("users survived rollback")
	}
	run(changes, migrate.Options{})
	exec("CREATE TABLE invoices (id INTEGER PRIMARY KEY)")
	exec("INSERT INTO invoices VALUES (1)")
	edit := change{"invoice_status", func(s *schema.Editor) {
		s.AddColumn("invoices", schema.String("status", 32).Default("customer's"))
		s.Index("invoices", "idx_invoice_status", "status")
		s.SQL("UPDATE invoices SET status='paid;in full' WHERE id=1")
	}, func(s *schema.Editor) {
		s.DropIndex("invoices", "idx_invoice_status")
		s.DropColumn("invoices", "status")
	}}
	group := []migrate.Change{edit.registered()}
	run(group, migrate.Options{})
	count("SELECT COUNT(*) FROM invoices WHERE status='paid;in full'", 1)
	exec("INSERT INTO invoices (id) VALUES (2)")
	count("SELECT COUNT(*) FROM invoices WHERE status='customer''s'", 1)
	run(group, migrate.Options{Rollback: true, Step: 1})
	count("SELECT COUNT(*) FROM invoices", 2)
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
			r, e := migrate.Run(context.Background(), db, group, migrate.Options{})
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
	exec("CREATE TABLE incidents (monitor_id INTEGER NOT NULL,resolved_at TIMESTAMP NULL)")
	incident := migrations.UniqueOpenIncident{}
	guard := []migrate.Change{migrate.Typed("app", "default", "incident_guard", "incident.go", incident)}
	run(guard, migrate.Options{})
	exec("INSERT INTO incidents (monitor_id,resolved_at) VALUES (1,NULL)")
	if db.Exec("INSERT INTO incidents (monitor_id,resolved_at) VALUES (1,NULL)").Error == nil {
		t.Fatal("duplicate open incident accepted")
	}
	exec("UPDATE incidents SET resolved_at=CURRENT_TIMESTAMP")
	exec("INSERT INTO incidents (monitor_id,resolved_at) VALUES (1,NULL)")
	run(guard, migrate.Options{Rollback: true})
	run(guard, migrate.Options{})
	// Reject the history write after successful DDL to exercise the bookkeeping boundary.
	const historyFailure = "migration_contract:history_failure"
	if err := db.Callback().Create().Before("gorm:create").Register(historyFailure, func(tx *gorm.DB) {
		if tx.Statement.Table == "migrations" {
			tx.AddError(errors.New("history rejected"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	history := []migrate.Change{change{"history_failure", func(s *schema.Editor) { s.CreateTable("history_probe", schema.ID("id")) }, nil}.registered()}
	if _, err := migrate.Run(ctx, db, history, migrate.Options{}); err == nil || !strings.Contains(err.Error(), "history rejected") {
		t.Fatalf("history failure = %v", err)
	}
	if err := db.Callback().Create().Remove(historyFailure); err != nil {
		t.Fatal(err)
	}
	implicit := engine == "mysql" || engine == "mariadb"
	count("SELECT COUNT(*) FROM migrations WHERE name='history_failure'", 0)
	if db.Migrator().HasTable("history_probe") != implicit {
		t.Fatal("history failure left inconsistent DDL")
	}
	if implicit {
		exec("DROP TABLE history_probe")
		exec("DELETE FROM migration_attempts WHERE name='history_failure'")
	}
	// Exercise defaults whose encoding differs with MySQL string escaping modes.
	literals := change{"literal_defaults", func(s *schema.Editor) {
		s.CreateTable("literal_defaults", schema.ID("id"), schema.Text("text_value").Default("a\\b'c"), schema.String("limited", 30).Default("a\\b'c"))
	}, func(s *schema.Editor) { s.DropTable("literal_defaults") }}
	run([]migrate.Change{literals.registered()}, migrate.Options{})
	exec("INSERT INTO literal_defaults (id) VALUES (1)")
	var values struct{ TextValue, Limited string }
	if err := db.Table("literal_defaults").Take(&values).Error; err != nil || values.TextValue != "a\\b'c" || values.Limited != values.TextValue {
		t.Fatal(values, err)
	}
	run([]migrate.Change{literals.registered()}, migrate.Options{Rollback: true})
	broken := []migrate.Change{change{"broken", func(s *schema.Editor) {
		s.CreateTable("partial_change", schema.Integer("n"))
		s.SQL("INSERT INTO absent_table VALUES (1)")
	}, nil}.registered()}
	_, err := migrate.Run(ctx, db, broken, migrate.Options{})
	if err == nil || !strings.Contains(err.Error(), "statement 2 of 2") {
		t.Fatalf("failure position: %v", err)
	}
	count("SELECT COUNT(*) FROM migrations WHERE name='broken'", 0)
	partial := engine == "mysql" || engine == "mariadb"
	if db.Migrator().HasTable("partial_change") != partial {
		t.Fatal("unexpected DDL recovery state")
	}
	if partial {
		_, err = migrate.Run(ctx, db, broken, migrate.Options{})
		if err == nil || !strings.Contains(err.Error(), "migration_attempts") {
			t.Fatalf("unprotected retry: %v", err)
		}
	}
}
