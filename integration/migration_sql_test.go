//go:build integration_migrations

package integration_test

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"strings"
	"unicode"
)

// Connection is the SQL execution surface shared by pools, pinned connections and transactions.
type Connection interface {
	// ExecContext runs migration statements on the selected session.
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	// QueryContext reads catalog and history rows on the selected session.
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	// QueryRowContext preserves missing-row errors for single-record lookups.
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// session carries the dialect and context alongside one physical SQL connection.
type session struct {
	dsn     string
	ctx     context.Context
	conn    Connection
	dialect string
}

// sqlResult retains statement errors and affected rows for history consistency checks.
type sqlResult struct {
	Error        error
	RowsAffected int64
}

// sqlQuery defers execution until the expected result shape is known.
type sqlQuery struct {
	db    *session
	query string
	args  []any
}

// bind uses PostgreSQL positional parameters while retaining SQL literals verbatim.
func (db *session) bind(query string, args ...any) string {
	if db.dialect != "postgres" || len(args) == 0 {
		return query
	}
	var out strings.Builder
	quoted := byte(0)
	number := 0
	for i := 0; i < len(query); i++ {
		ch := query[i]
		if quoted != 0 {
			out.WriteByte(ch)
			if ch == quoted {
				if i+1 < len(query) && query[i+1] == quoted {
					i++
					out.WriteByte(query[i])
				} else {
					quoted = 0
				}
			}
			continue
		}
		if ch == '\'' || ch == '"' {
			quoted = ch
		}
		if ch == '?' {
			number++
			fmt.Fprintf(&out, "$%d", number)
		} else {
			out.WriteByte(ch)
		}
	}
	return out.String()
}

// Exec executes DDL or history writes on the pinned session.
func (db *session) Exec(query string, args ...any) sqlResult {
	result, err := db.conn.ExecContext(db.ctx, db.bind(query, args...), args...)
	if err != nil {
		return sqlResult{Error: err}
	}
	count, err := result.RowsAffected()
	return sqlResult{Error: err, RowsAffected: count}
}

// Raw preserves query arguments for typed result scanning.
func (db *session) Raw(query string, args ...any) *sqlQuery {
	return &sqlQuery{db: db, query: query, args: args}
}

// Row returns a single row for catalog queries that require missing-row detection.
func (q *sqlQuery) Row() *sql.Row {
	return q.db.conn.QueryRowContext(q.db.ctx, q.db.bind(q.query, q.args...), q.args...)
}

// columnKey matches SQL snake case columns to migration metadata fields.
func columnKey(value string) string {
	return strings.Map(func(r rune) rune {
		if r == '_' {
			return -1
		}
		return unicode.ToLower(r)
	}, value)
}

// Scan handles catalog rows whose optional legacy metadata columns may be absent or null.
func (q *sqlQuery) Scan(dest any) sqlResult {
	rows, err := q.db.conn.QueryContext(q.db.ctx, q.db.bind(q.query, q.args...), q.args...)
	if err != nil {
		return sqlResult{Error: err}
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return sqlResult{Error: err}
	}
	target := reflect.ValueOf(dest).Elem()
	slice := target.Kind() == reflect.Slice
	for rows.Next() {
		value := target
		if slice {
			value = reflect.New(target.Type().Elem()).Elem()
		}
		values := make([]any, len(columns))
		nullStrings := map[int]*sql.NullString{}
		for i, column := range columns {
			var field reflect.Value
			if value.Kind() == reflect.Struct {
				for j := 0; j < value.NumField(); j++ {
					if columnKey(value.Type().Field(j).Name) == columnKey(column) {
						field = value.Field(j)
						break
					}
				}
			} else if i == 0 {
				field = value
			}
			if !field.IsValid() {
				var ignored any
				values[i] = &ignored
				continue
			}
			if field.Kind() == reflect.String {
				nullable := new(sql.NullString)
				values[i] = nullable
				nullStrings[i] = nullable
			} else {
				values[i] = field.Addr().Interface()
			}
		}
		if err := rows.Scan(values...); err != nil {
			return sqlResult{Error: err}
		}
		for i, nullable := range nullStrings {
			if value.Kind() == reflect.String {
				value.SetString(nullable.String)
			} else {
				for j := 0; j < value.NumField(); j++ {
					if columnKey(value.Type().Field(j).Name) == columnKey(columns[i]) {
						value.Field(j).SetString(nullable.String)
						break
					}
				}
			}
		}
		if slice {
			target.Set(reflect.Append(target, value))
		}
	}
	return sqlResult{Error: rows.Err()}
}

// WithContext retains the pinned session during cleanup after cancellation.
func (db *session) WithContext(ctx context.Context) *session {
	copy := *db
	copy.ctx = ctx
	return &copy
}

// Transaction commits history atomically with transactional DDL.
func (db *session) Transaction(fn func(*session) error) error {
	beginner, ok := db.conn.(interface {
		BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error)
	})
	if !ok {
		return fmt.Errorf("migration connection cannot begin a transaction")
	}
	tx, err := beginner.BeginTx(db.ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	current := *db
	current.conn = tx
	if err := fn(&current); err != nil {
		return err
	}
	return tx.Commit()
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

// HasColumn checks engine metadata for migration assertions.
func (db *session) HasColumn(table, column string) bool {
	if db.dialect == "sqlite" {
		var columns []struct{ Name string }
		if db.Raw("PRAGMA table_info("+table+")").Scan(&columns).Error != nil {
			return false
		}
		for _, c := range columns {
			if c.Name == column {
				return true
			}
		}
		return false
	}
	var exists bool
	query := "SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema=DATABASE() AND table_name=? AND column_name=?)"
	if db.dialect == "postgres" {
		query = "SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name=? AND column_name=?)"
	}
	_ = db.Raw(query, table, column).Scan(&exists)
	return exists
}

// HasTable verifies previews and transactional failures preserve schema state.
func (db *session) HasTable(table string) bool {
	var exists bool
	query := "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name=?)"
	if db.dialect == "postgres" {
		query = "SELECT to_regclass(?) IS NOT NULL"
	}
	if db.dialect == "mysql" {
		query = "SELECT EXISTS(SELECT 1 FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name=?)"
	}
	_ = db.Raw(query, table).Scan(&exists)
	return exists
}

// Take reads the fixture row used for literal default checks.
func (t testTable) Take(dest any) sqlResult {
	return t.db.Raw("SELECT * FROM " + t.name + " LIMIT 1").Scan(dest)
}

// openTestSQL verifies readiness before the integration suite starts.
func openTestSQL(driver, dsn string) (*session, error) {
	pool, err := sql.Open(driver, dsn)
	if err != nil {
		return nil, err
	}
	if err = pool.Ping(); err != nil {
		pool.Close()
		return nil, err
	}
	dialect := driver
	if dialect == "pgx" {
		dialect = "postgres"
	}
	if dialect == "goforj-sqlite" {
		dialect = "sqlite"
	}
	return &session{ctx: context.Background(), conn: pool, dialect: dialect, dsn: dsn}, nil
}
