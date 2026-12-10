package migrate

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/goforj/goforj/schema"
	"gorm.io/gorm"
)

// runSQLite groups adjacent changes by enforcement mode. SQLite only accepts
// changes to foreign_keys outside a transaction on the same physical connection.
func runSQLite(db *gorm.DB, changes []Change, opts Options) ([]Result, error) {
	var results []Result
	rebuild := false
	var next *schema.Plan
	var nextName string
	for {
		var batch []Result
		previous := next
		next = nil
		err := sqliteTransaction(db, rebuild, func() error {
			if err := ensureMigrationsTable(db); err != nil {
				return err
			}
			// Another runner can advance history between transactions.
			pending, err := pendingChanges(db, changes, opts)
			if err != nil {
				return err
			}
			for _, change := range pending {
				var plan schema.Plan
				if previous != nil && nextName == change.name {
					// Reuse only the compiled direction. The locked history read supplies the current rollback ID.
					plan = *previous
				} else {
					plan, err = change.compile("sqlite", opts.Rollback)
					if err != nil {
						return err
					}
				}
				needsRebuild, err := sqliteRebuild(plan.Statements)
				if err != nil {
					return fmt.Errorf("migration %s: %w", change.name, err)
				}
				if needsRebuild != rebuild {
					next, nextName = &plan, change.name
					break
				}
				start, end := 0, len(plan.Statements)
				if rebuild {
					start, end = 1, end-1
				}
				if err := applyStatements(db, plan, start, end); err != nil {
					return fmt.Errorf("migration %s: %w", change.name, err)
				}
				if err := recordHistory(db, change, opts.Rollback); err != nil {
					return fmt.Errorf("migration %s: %w", change.name, err)
				}
				if rebuild {
					if err := checkSQLiteForeignKeys(db); err != nil {
						return fmt.Errorf("migration %s: %w", change.name, err)
					}
				}
				batch = append(batch, Result{Name: change.name, Statements: plan.Statements})
			}
			return nil
		})
		if err != nil {
			return results, err
		}
		results = append(results, batch...)
		if next == nil {
			return results, nil
		}
		if opts.Step > 0 {
			opts.Step -= len(batch)
		}
		rebuild = !rebuild
	}
}

// sqliteTransaction holds the writer lock through history reconciliation and DDL.
// A failed cleanup must never return an open transaction or disabled enforcement to the pool.
func sqliteTransaction(db *gorm.DB, rebuild bool, fn func() error) (err error) {
	cleanup := db.WithContext(context.WithoutCancel(db.Statement.Context))
	restore := func(query string) {
		if cleanupErr := cleanup.Exec(query).Error; cleanupErr != nil {
			_ = db.Statement.ConnPool.(*sql.Conn).Raw(func(any) error { return driver.ErrBadConn })
			err = errors.Join(err, fmt.Errorf("%s: %w", query, cleanupErr))
		}
	}
	if rebuild {
		var enabled bool
		if err := db.Raw("PRAGMA foreign_keys").Scan(&enabled).Error; err != nil {
			return err
		}
		if enabled {
			defer restore("PRAGMA foreign_keys = ON")
			if err := db.Exec("PRAGMA foreign_keys = OFF").Error; err != nil {
				return err
			}
		}
	}
	if err := db.Exec("BEGIN IMMEDIATE").Error; err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			restore("ROLLBACK")
		}
	}()
	if err := fn(); err != nil {
		return err
	}
	err = db.Exec("COMMIT").Error
	committed = err == nil
	return err
}

// sqliteDatabase identifies a namespace attached to the physical migration connection.
type sqliteDatabase struct {
	Seq  int
	Name string
}

// sqliteDatabases includes temporary and attached objects visible to a migration on this connection.
func sqliteDatabases(db *gorm.DB) ([]sqliteDatabase, error) {
	var databases []sqliteDatabase
	err := db.Raw("PRAGMA database_list").Scan(&databases).Error
	return databases, err
}

// checkSQLiteForeignKeys checks every database because SQLite suspends enforcement for the entire connection.
func checkSQLiteForeignKeys(db *gorm.DB) error {
	databases, err := sqliteDatabases(db)
	if err != nil {
		return err
	}
	for _, namespace := range databases {
		var child, parent string
		var rowID sql.NullInt64 // WITHOUT ROWID child tables report NULL.
		var constraint int
		query := "PRAGMA " + quoteIdentifier(namespace.Name) + ".foreign_key_check"
		err := db.Statement.ConnPool.QueryRowContext(db.Statement.Context, query).Scan(&child, &rowID, &parent, &constraint)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return fmt.Errorf("foreign_key_check in %s: %w", namespace.Name, err)
		}
		return fmt.Errorf("foreign_key_check: %s references a missing row in %s (database %s)", child, parent, namespace.Name)
	}
	return nil
}

// SQLite accepts SQL comments between pragma tokens and quoted identifiers and values.
const (
	sqliteSpace       = `(?:\s|--[^\n]*(?:\n|$)|/\*(?s:.*?)\*/)*`
	sqliteIdentifier  = `(?:[\w]+|"[^"]*"|'[^']*'|\x60[^\x60]*\x60|\[[^\]]*\])`
	sqliteForeignKeys = `(?:foreign_keys\b|"foreign_keys"|'foreign_keys'|\x60foreign_keys\x60|\[foreign_keys\])`
)

// sqlitePragmaPrefix leaves the assignment or read after an optional schema qualifier.
var sqlitePragmaPrefix = regexp.MustCompile(`(?i)^` + sqliteSpace + `(?:;` + sqliteSpace + `)*pragma\b` + sqliteSpace +
	`(?:` + sqliteIdentifier + sqliteSpace + `\.` + sqliteSpace + `)?` + sqliteForeignKeys + sqliteSpace)

// sqlitePragmaRead permits a statement terminator and trailing comments on a read.
var sqlitePragmaRead = regexp.MustCompile(`^(?:;` + sqliteSpace + `)*$`)

// sqlitePragmaValue accepts the assignment and parenthesized SQLite pragma forms.
var sqlitePragmaValue = regexp.MustCompile(`(?i)^(?:=` + sqliteSpace + `(` + sqliteIdentifier + `)|\(` +
	sqliteSpace + `(` + sqliteIdentifier + `)` + sqliteSpace + `\))` + sqliteSpace + `;?` + sqliteSpace + `$`)

// sqliteRebuild requires an explicit OFF/ON pair around one direction so a
// misplaced pragma cannot silently turn a parent-table drop into a cascading delete.
func sqliteRebuild(statements []string) (bool, error) {
	off, on := false, false
	for i, statement := range statements {
		prefix := sqlitePragmaPrefix.FindStringIndex(statement)
		if prefix == nil {
			continue
		}
		value := statement[prefix[1]:]
		if sqlitePragmaRead.MatchString(value) {
			continue
		}
		match := sqlitePragmaValue.FindStringSubmatch(value)
		if match == nil {
			return false, fmt.Errorf("invalid SQLite foreign_keys assignment %q", value)
		}
		switch strings.ToLower(strings.Trim(match[1]+match[2], "'\"`[]")) {
		case "0", "off", "false", "no":
			if i == 0 {
				off = true
				continue
			}
		case "1", "on", "true", "yes":
			if i == len(statements)-1 {
				on = true
				continue
			}
		}
		return false, fmt.Errorf("use PRAGMA foreign_keys = OFF first and PRAGMA foreign_keys = ON last in a SQLite rebuild")
	}
	if off != on {
		return false, fmt.Errorf("SQLite rebuild requires both PRAGMA foreign_keys = OFF and PRAGMA foreign_keys = ON")
	}
	return off, nil
}
