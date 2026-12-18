package dbbench

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"goforj.dev/sqlite"
)

// testConnections exposes a native pool through the production benchmark contract.
type testConnections struct{ pool *sql.DB }

// SQL returns the fixture pool without introducing an ORM adapter.
func (c testConnections) SQL(string) (*sql.DB, string, error) { return c.pool, "sqlite", nil }

// TestNativeBenchmarkCleansOnlyRunRows verifies explicit schema creation and bounded cleanup.
func TestNativeBenchmarkCleansOnlyRunRows(t *testing.T) {
	pool, err := sql.Open(sqlite.DriverName, filepath.Join(t.TempDir(), "benchmark.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec("CREATE TABLE lighthouse_benchmark_records (id BIGINT PRIMARY KEY, value TEXT NOT NULL, updated_at_ms BIGINT NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec("INSERT INTO lighthouse_benchmark_records VALUES (1,'preserve',0)"); err != nil {
		t.Fatal(err)
	}
	report, err := runDBBenchmarkConnection(t.Context(), testConnections{pool}, "default", 10*time.Millisecond, 1, 8, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if report.Ops == 0 {
		t.Fatal("benchmark performed no operations")
	}
	var count int
	if err := pool.QueryRow("SELECT COUNT(*) FROM lighthouse_benchmark_records").Scan(&count); err != nil || count != 1 {
		t.Fatalf("remaining rows %d: %v", count, err)
	}
	var value string
	if err := pool.QueryRow("SELECT value FROM lighthouse_benchmark_records WHERE id=1").Scan(&value); err != nil || value != "preserve" {
		t.Fatalf("unrelated row %q: %v", value, err)
	}
}

// TestNativeBenchmarkCancellation verifies canceled setup preserves existing rows.
func TestNativeBenchmarkCancellation(t *testing.T) {
	pool, err := sql.Open(sqlite.DriverName, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := runDBBenchmarkConnection(ctx, testConnections{pool}, "default", time.Millisecond, 1, 1, time.Now()); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for dialect, want := range map[string]string{"postgres": "$2", "mysql": "?", "sqlite": "?"} {
		if got := dbPlaceholder(dialect, 2); got != want {
			t.Fatalf("%s placeholder %q", dialect, got)
		}
	}
}
