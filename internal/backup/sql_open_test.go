package backup

import (
	"path/filepath"
	"testing"

	"goforj.dev/sqlite"
)

// TestSQLConnectionDetailsBuildsUTCMySQLDSN verifies portable operations share the framework's UTC contract.
func TestSQLConnectionDetailsBuildsUTCMySQLDSN(t *testing.T) {
	driver, dsn, err := sqlConnectionDetails(Connection{
		Driver:   "mysql",
		Database: "app",
		Host:     "database",
		Port:     "3307",
		Username: "user",
		Password: "secret",
	})
	if err != nil {
		t.Fatalf("sql connection details: %v", err)
	}
	if driver != "mysql" {
		t.Fatalf("driver = %q, want mysql", driver)
	}
	want := "user:secret@tcp(database:3307)/app?parseTime=true&loc=UTC&time_zone=%27%2B00%3A00%27"
	if dsn != want {
		t.Fatalf("DSN = %q, want %q", dsn, want)
	}
}

// TestSQLConnectionDetailsPreservesCustomMySQLDSN verifies timezone overrides remain an explicit caller choice.
func TestSQLConnectionDetailsPreservesCustomMySQLDSN(t *testing.T) {
	want := "user:secret@tcp(database:3307)/app?parseTime=true&loc=America%2FChicago&time_zone=%27-05%3A00%27"
	driver, dsn, err := sqlConnectionDetails(Connection{Driver: "mysql", DSN: want})
	if err != nil {
		t.Fatalf("sql connection details: %v", err)
	}
	if driver != "mysql" {
		t.Fatalf("driver = %q, want mysql", driver)
	}
	if dsn != want {
		t.Fatalf("custom DSN = %q, want %q", dsn, want)
	}
}

// TestSQLConnectionDetailsBuildsUTCPostgresDSN verifies portable operations establish UTC sessions.
func TestSQLConnectionDetailsBuildsUTCPostgresDSN(t *testing.T) {
	driver, dsn, err := sqlConnectionDetails(Connection{
		Driver:   "postgres",
		Database: "app",
		Host:     "database",
		Port:     "5433",
		Username: "user",
		Password: "secret",
	})
	if err != nil {
		t.Fatalf("sql connection details: %v", err)
	}
	if driver != "pgx" {
		t.Fatalf("driver = %q, want pgx", driver)
	}
	want := "postgres://user:secret@database:5433/app?sslmode=disable&timezone=UTC"
	if dsn != want {
		t.Fatalf("DSN = %q, want %q", dsn, want)
	}
}

// TestSQLConnectionDetailsSQLite preserves configured paths and custom pragmas with the registered driver.
func TestSQLConnectionDetailsSQLite(t *testing.T) {
	for _, connection := range []Connection{
		{Driver: "sqlite", Database: "./_data/app.db"},
		{Driver: "sqlite3", DSN: "file:app.db?_pragma=foreign_keys(1)&_pragma=busy_timeout(1234)"},
	} {
		driver, dsn, err := sqlConnectionDetails(connection)
		if err != nil {
			t.Fatal(err)
		}
		want := connection.DSN
		if want == "" {
			want = connection.Database
		}
		if driver != sqlite.DriverName || dsn != want {
			t.Fatalf("connection details = %q, %q; want %q, %q", driver, dsn, sqlite.DriverName, want)
		}
	}
}

// TestOpenSQLConnectionSQLitePragmas checks custom DSNs configure the database used by portable backups.
func TestOpenSQLConnectionSQLitePragmas(t *testing.T) {
	connection, err := OpenSQLConnection(t.Context(), Connection{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "app.db") + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(1234)"})
	if err != nil {
		t.Fatal(err)
	}
	defer connection.DB.Close()
	for pragma, want := range map[string]int{"foreign_keys": 1, "busy_timeout": 1234} {
		var got int
		if err := connection.DB.QueryRow("PRAGMA " + pragma).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("%s = %d, want %d", pragma, got, want)
		}
	}
}
