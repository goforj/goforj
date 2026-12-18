package migrate

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
)

// openTestSQL opens the same SQLite driver used by generated Projects.
func openTestSQL(dsn string) (*session, error) {
	db, err := sql.Open("goforj-sqlite", dsn)
	return &session{ctx: context.Background(), conn: db, dialect: "sqlite"}, err
}

// DB exposes the fixture pool for connection limit and cleanup assertions.
func (db *session) DB() (*sql.DB, error) {
	pool, ok := db.conn.(*sql.DB)
	if !ok {
		return nil, fmt.Errorf("not a pool")
	}
	return pool, nil
}

// Connection pins fixture setup to the same session as migration execution.
func (db *session) Connection(fn func(*session) error) error {
	pool, err := db.DB()
	if err != nil {
		return err
	}
	conn, err := pool.Conn(db.ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	current := *db
	current.conn = conn
	return fn(&current)
}

// testTable provides count queries for history assertions.
type testTable struct {
	db   *session
	name string
}

// Table selects fixture bookkeeping for aggregate assertions.
func (db *session) Table(name string) testTable { return testTable{db, name} }

// Count reads the table size using database/sql.
func (t testTable) Count(dest *int64) sqlResult {
	return t.db.Raw("SELECT COUNT(*) FROM " + t.name).Scan(dest)
}

// Migrator keeps schema assertions independent from driver implementations.
func (db *session) Migrator() *session { return db }

// HasColumn inspects fixture metadata using the same pragma as the runner.
func (db *session) HasColumn(table, column string) bool {
	var columns []struct{ Name string }
	if db.Raw("PRAGMA table_info("+quoteIdentifier(table)+")").Scan(&columns).Error != nil {
		return false
	}
	for _, c := range columns {
		if c.Name == column {
			return true
		}
	}
	return false
}

// HasTable verifies previews leave the schema unchanged.
func (db *session) HasTable(table string) bool {
	var exists bool
	_ = db.Raw("SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name=?)", table).Scan(&exists)
	return exists
}

// TestPostgresParametersPreserveSQL keeps raw migration SQL independent from bookkeeping binding.
func TestPostgresParametersPreserveSQL(t *testing.T) {
	db := &session{dialect: "postgres"}
	for _, tc := range []struct {
		query string
		args  []any
		want  string
	}{
		{"SELECT payload ? 'key'", nil, "SELECT payload ? 'key'"},
		{"SELECT '?' AS literal, ? AS value", []any{1}, "SELECT '?' AS literal, $1 AS value"},
		{"SELECT 'it''s ?', ?, ?", []any{1, 2}, "SELECT 'it''s ?', $1, $2"},
	} {
		if got := db.bind(tc.query, tc.args...); got != tc.want {
			t.Errorf("bind(%q) = %q, want %q", tc.query, got, tc.want)
		}
	}
}
