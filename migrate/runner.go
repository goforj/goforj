// Package migrate executes ordered App migrations and maintains their database history.
package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"goforj.dev/schema"
)

// Options controls the direction, preview and maximum number of changes on one connection.
type Options struct {
	Rollback, Preview bool
	// Step caps the number of changes. Zero processes the full stream.
	Step int
	// Stream identifies the owner even when its catalog is empty.
	Stream Stream
}

// Result identifies each completed change or its pending SQL in a preview.
type Result struct {
	Name       string
	Statements []string
}

// Run executes an already ordered migration stream on the resolved connection.
// A pinned connection keeps its session settings. Inside a caller-owned transaction only previews are supported.
func Run(ctx context.Context, db Connection, dialect string, changes []Change, opts Options) ([]Result, error) {
	if opts.Step < 0 {
		return nil, fmt.Errorf("migration step must be nonnegative, got %d", opts.Step)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	current := &session{ctx: ctx, conn: db, dialect: dialect}
	switch source := db.(type) {
	case interface {
		Conn(context.Context) (*sql.Conn, error)
	}:
		conn, err := source.Conn(ctx)
		if err != nil {
			return nil, err
		}
		defer conn.Close()
		current.conn = conn
	case *sql.Tx:
		if !opts.Preview {
			return nil, errors.New("run migrations outside the caller's transaction so the runner can manage commits and locks")
		}
	}
	return runOnConnection(current, changes, opts)
}

// runOnConnection keeps catalog lookups, execution, and history on the same database session.
func runOnConnection(conn *session, changes []Change, opts Options) ([]Result, error) {
	if opts.Preview {
		return run(conn, changes, opts)
	}
	if conn.dialect == "sqlite" {
		return runSQLite(conn, changes, opts)
	}
	var results []Result
	err := locked(conn, func(conn *session) error {
		if err := ensureMigrationsTable(conn); err != nil {
			return err
		}
		var err error
		results, err = run(conn, changes, opts)
		return err
	})
	return results, err
}

// locked pins database locks to the same session that executes the changes.
func locked(db *session, fn func(*session) error) (err error) {
	switch db.dialect {
	case "postgres":
		if err = db.Exec("SELECT pg_advisory_lock(196832465, 1)").Error; err != nil {
			return err
		}
		defer func() {
			err = errors.Join(err, db.WithContext(context.Background()).Exec("SELECT pg_advisory_unlock(196832465, 1)").Error)
		}()
	case "mysql":
		var acquired int
		if err = db.Raw("SELECT GET_LOCK(SHA2(CONCAT('goforj.migrations.', DATABASE()), 256), 30)").Scan(&acquired).Error; err != nil {
			return err
		}
		if acquired != 1 {
			return fmt.Errorf("timed out acquiring migration lock")
		}
		defer func() {
			err = errors.Join(err, db.WithContext(context.Background()).Exec("SELECT RELEASE_LOCK(SHA2(CONCAT('goforj.migrations.', DATABASE()), 256))").Error)
		}()
	default:
		return fmt.Errorf("unsupported migration driver %q", db.dialect)
	}
	return fn(db)
}

// hasHistory checks the visible history table without creating or upgrading it during a preview.
func hasHistory(db *session) (bool, error) {
	var query string
	switch db.dialect {
	case "postgres":
		query = "SELECT to_regclass('migrations') IS NOT NULL"
	case "mysql":
		return mysqlTableExists(db, "migrations")
	case "sqlite":
		query = "SELECT EXISTS(SELECT 1 FROM main.sqlite_schema WHERE type='table' AND name='migrations' COLLATE NOCASE)"
	default:
		return false, fmt.Errorf("unsupported migration driver %q", db.dialect)
	}
	var exists bool
	err := db.Raw(query).Scan(&exists).Error
	return exists, err
}

// mysqlTableExists lets previews inspect bookkeeping without creating tables in a fresh database.
func mysqlTableExists(db *session, name string) (bool, error) {
	var exists bool
	err := db.Raw("SELECT EXISTS(SELECT 1 FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name=?)", name).Scan(&exists).Error
	return exists, err
}

// run reads history under the database lock and applies each pending change in order.
func run(db *session, changes []Change, opts Options) ([]Result, error) {
	if db.dialect == "mysql" {
		if err := checkAttempts(db, opts.Preview); err != nil {
			return nil, err
		}
	}
	ordered, err := pendingChanges(db, changes, opts)
	if err != nil {
		return nil, err
	}
	var results []Result
	for _, change := range ordered {
		plan, err := change.compile(db.dialect, opts.Rollback)
		if err != nil {
			return results, err
		}
		if opts.Preview && db.dialect == "sqlite" {
			if _, err := sqliteRebuild(plan.Statements); err != nil {
				return results, fmt.Errorf("migration %s: %w", change.name, err)
			}
		}
		if opts.Preview {
			for i := range plan.Statements {
				target, dropsIndex := plan.IndexDrops[i]
				if !dropsIndex {
					continue
				}
				statement, err := resolveIndexDrop(db, target, plan.ConcurrentIndex != nil, true)
				if err != nil {
					return results, fmt.Errorf("migration %s: %w", change.name, err)
				}
				plan.Statements[i] = statement
			}
		} else if err := execute(db, change, plan, opts.Rollback); err != nil {
			return results, fmt.Errorf("migration %s: %w", change.name, err)
		}
		results = append(results, Result{Name: change.name, Statements: plan.Statements})
	}
	return results, nil
}

// compile preserves the declaration order for both preview and execution.
func (c plannedChange) compile(driver string, down bool) (schema.Plan, error) {
	direction := c.migration.Up
	if down {
		direction = c.migration.Down
	}
	plan, err := schema.Compile(driver, direction)
	if err != nil {
		return schema.Plan{}, fmt.Errorf("migration %s: %w", c.name, err)
	}
	return plan, nil
}

// applyStatements resolves table-owned index names at the point of execution, after preceding DDL.
func applyStatements(db *session, plan schema.Plan, start, end int) error {
	for i := start; i < end; i++ {
		statement := plan.Statements[i]
		if target, ok := plan.IndexDrops[i]; ok {
			resolved, err := resolveIndexDrop(db, target, false, false)
			if err != nil {
				return fmt.Errorf("statement %d of %d: %w", i-start+1, end-start, err)
			}
			statement = resolved
		}
		if err := db.Exec(statement).Error; err != nil {
			return fmt.Errorf("statement %d of %d: %w", i-start+1, end-start, err)
		}
	}
	return nil
}

// recordHistory requires exactly one history row to change after a successful migration direction.
func recordHistory(db *session, c plannedChange, down bool) error {
	if down {
		deleted := db.Exec("DELETE FROM "+historyTable(db)+" WHERE id = ?", c.historyID)
		if deleted.Error != nil {
			return deleted.Error
		}
		if deleted.RowsAffected != 1 {
			return fmt.Errorf("history entry disappeared for %s/%s/%s", c.app, c.connection, c.name)
		}
		return nil
	}
	inserted := db.Exec("INSERT INTO "+historyTable(db)+" (name,app,connection,source_path,applied_at) VALUES (?,?,?,?,?)", c.name, c.app, c.connection, c.path, time.Now().UTC())
	if inserted.Error != nil {
		return inserted.Error
	}
	if inserted.RowsAffected != 1 {
		return fmt.Errorf("history insert for %s/%s/%s affected %d rows", c.app, c.connection, c.name, inserted.RowsAffected)
	}
	return nil
}

// execute commits PostgreSQL history with ordinary DDL and guards against replay after implicit commits.
func execute(db *session, c plannedChange, plan schema.Plan, down bool) error {
	fn := func(db *session) error {
		if err := applyStatements(db, plan, 0, len(plan.Statements)); err != nil {
			return err
		}
		return recordHistory(db, c, down)
	}
	switch db.dialect {
	case "postgres":
		if plan.ConcurrentIndex != nil {
			if err := applyConcurrentIndex(db, *plan.ConcurrentIndex, plan.Statements[0]); err != nil {
				return err
			}
			return recordHistory(db, c, down)
		}
		return db.Transaction(fn)
	case "mysql":
		dir := "up"
		if down {
			dir = "down"
		}
		if err := db.Exec("INSERT INTO migration_attempts (name,direction) VALUES (?,?)", c.name, dir).Error; err != nil {
			return fmt.Errorf("cannot start %s: inspect migration_attempts and reconcile previous DDL before retry: %w", dir, err)
		}
		if err := applyStatements(db, plan, 0, len(plan.Statements)); err != nil {
			return fmt.Errorf("inspect completed statements and migration_attempts before retry: %w", err)
		}
		return db.Transaction(func(tx *session) error {
			if err := recordHistory(tx, c, down); err != nil {
				return fmt.Errorf("history write after %d completed statements: %w", len(plan.Statements), err)
			}
			return tx.Exec("DELETE FROM migration_attempts WHERE name = ?", c.name).Error
		})
	default:
		return fn(db)
	}
}

// checkAttempts blocks replay after an interrupted implicit commit and keeps previews read-only.
func checkAttempts(db *session, preview bool) error {
	if preview {
		exists, err := mysqlTableExists(db, "migration_attempts")
		if err != nil || !exists {
			return err
		}
	} else if err := db.Exec("CREATE TABLE IF NOT EXISTS migration_attempts (name VARCHAR(255) PRIMARY KEY, direction VARCHAR(4) NOT NULL)").Error; err != nil {
		return err
	}

	var prior []string
	if err := db.Raw("SELECT name FROM migration_attempts LIMIT 1").Scan(&prior).Error; err != nil {
		return err
	}
	if len(prior) > 0 {
		return fmt.Errorf("migration %s is unfinished: reconcile its DDL and migration_attempts before continuing", prior[0])
	}
	return nil
}
