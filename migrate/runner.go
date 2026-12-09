// Package migrate executes ordered App migrations and maintains their database history.
package migrate

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/goforj/goforj/schema"
	"gorm.io/gorm"
)

// Options controls the direction, preview and maximum number of changes on one connection.
type Options struct {
	Rollback, Preview bool
	Step              int
}

// Result identifies each completed change or its pending SQL in a preview.
type Result struct {
	Name       string
	Statements []string
}

// Run executes an already ordered migration stream on the resolved connection.
func Run(ctx context.Context, db *gorm.DB, changes []Change, opts Options) ([]Result, error) {
	db = db.WithContext(ctx)
	if opts.Preview {
		return run(db, changes, opts)
	}
	var results []Result
	err := db.Connection(func(conn *gorm.DB) error {
		conn = conn.Session(&gorm.Session{SkipDefaultTransaction: true})
		return locked(conn, func(conn *gorm.DB) error {
			if err := ensureMigrationsTable(conn); err != nil {
				return err
			}
			if conn.Dialector.Name() == "mysql" {
				if err := prepareAttempts(conn); err != nil {
					return err
				}
			}
			var err error
			results, err = run(conn, changes, opts)
			return err
		})
	})
	if err != nil && db.Dialector.Name() == "sqlite" {
		results = nil
	}
	return results, err
}

// locked pins database locks to the same session that executes the changes.
func locked(db *gorm.DB, fn func(*gorm.DB) error) (err error) {
	switch db.Dialector.Name() {
	case "sqlite":
		if err = db.Exec("BEGIN IMMEDIATE").Error; err != nil {
			return err
		}
		committed := false
		defer func() {
			if !committed {
				_ = db.WithContext(context.Background()).Exec("ROLLBACK").Error
			}
		}()
		if err = fn(db); err != nil {
			return err
		}
		err = db.Exec("COMMIT").Error
		committed = err == nil
		return err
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
		return fmt.Errorf("unsupported migration driver %q", db.Dialector.Name())
	}
	return fn(db)
}

// hasHistory checks the visible history table without creating or upgrading it during a preview.
func hasHistory(db *gorm.DB) (bool, error) {
	var query string
	switch db.Dialector.Name() {
	case "postgres":
		query = "SELECT to_regclass('migrations') IS NOT NULL"
	case "mysql":
		query = "SELECT EXISTS(SELECT 1 FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name='migrations')"
	case "sqlite":
		query = "SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='migrations')"
	default:
		return false, fmt.Errorf("unsupported migration driver %q", db.Dialector.Name())
	}
	var exists bool
	err := db.Raw(query).Scan(&exists).Error
	return exists, err
}

// run reads history under the database lock and applies each pending change in order.
func run(db *gorm.DB, changes []Change, opts Options) ([]Result, error) {
	var names []string
	exists := true
	if opts.Preview {
		var err error
		exists, err = hasHistory(db)
		if err != nil {
			return nil, err
		}
	}
	if exists {
		if err := db.Table("migrations").Pluck("name", &names).Error; err != nil {
			return nil, err
		}
	}
	applied := map[string]bool{}
	for _, name := range names {
		applied[name] = true
	}
	var results []Result
	for i := range changes {
		idx := i
		if opts.Rollback {
			idx = len(changes) - 1 - i
		}
		change := changes[idx]
		if applied[change.name] != opts.Rollback {
			continue
		}
		if opts.Step > 0 && len(results) >= opts.Step {
			break
		}
		r := Result{Name: change.name}
		direction := change.migration.Up
		if opts.Rollback {
			direction = change.migration.Down
		}
		statements, err := schema.Statements(db.Dialector.Name(), direction)
		if err != nil {
			return results, fmt.Errorf("migration %s: %w", change.name, err)
		}
		r.Statements = statements
		if !opts.Preview {
			if err := execute(db, change, r.Statements, opts.Rollback); err != nil {
				return results, fmt.Errorf("migration %s: %w", change.name, err)
			}
		}
		results = append(results, r)
	}
	return results, nil
}

// execute commits history with transactional DDL and guards MySQL against replay after implicit commits.
func execute(db *gorm.DB, c Change, stmts []string, down bool) error {
	apply := func(db *gorm.DB) error {
		for i, stmt := range stmts {
			if err := db.Exec(stmt).Error; err != nil {
				return fmt.Errorf("statement %d of %d: %w", i+1, len(stmts), err)
			}
		}
		return nil
	}
	record := func(db *gorm.DB) error {
		if down {
			return db.Exec("DELETE FROM migrations WHERE name = ?", c.name).Error
		}
		return db.Table("migrations").Create(&migrationRecord{Name: c.name, App: c.app, Connection: c.connection, SourcePath: c.path, AppliedAt: time.Now().UTC()}).Error
	}
	fn := func(db *gorm.DB) error {
		if err := apply(db); err != nil {
			return err
		}
		return record(db)
	}
	switch db.Dialector.Name() {
	case "postgres":
		return db.Transaction(fn)
	case "mysql":
		dir := "up"
		if down {
			dir = "down"
		}
		if err := db.Exec("INSERT INTO migration_attempts (name,direction) VALUES (?,?)", c.name, dir).Error; err != nil {
			return fmt.Errorf("cannot start %s: inspect migration_attempts and reconcile previous DDL before retry: %w", dir, err)
		}
		if err := apply(db); err != nil {
			return fmt.Errorf("inspect completed statements and migration_attempts before retry: %w", err)
		}
		return db.Transaction(func(tx *gorm.DB) error {
			if err := record(tx); err != nil {
				return fmt.Errorf("history write after %d completed statements: %w", len(stmts), err)
			}
			return tx.Exec("DELETE FROM migration_attempts WHERE name = ?", c.name).Error
		})
	default:
		return fn(db)
	}
}

// prepareAttempts blocks both directions after a server implicitly committed part of a migration.
func prepareAttempts(db *gorm.DB) error {
	if err := db.Exec("CREATE TABLE IF NOT EXISTS migration_attempts (name VARCHAR(255) PRIMARY KEY, direction VARCHAR(4) NOT NULL)").Error; err != nil {
		return err
	}

	var prior []string
	if err := db.Table("migration_attempts").Limit(1).Pluck("name", &prior).Error; err != nil {
		return err
	}
	if len(prior) > 0 {
		return fmt.Errorf("migration %s is unfinished: reconcile its DDL and migration_attempts before continuing", prior[0])
	}
	return nil
}
