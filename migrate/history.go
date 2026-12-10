package migrate

import (
	"fmt"
	"strings"
	"time"

	"github.com/goforj/goforj/schema"

	"gorm.io/gorm"
)

// migrationRecord stores the migration identity fields that make app-scoped runs auditable.
type migrationRecord struct {
	ID         uint
	Name       string
	App        string
	Connection string
	SourcePath string
	AppliedAt  time.Time
}

// TableName keeps GORM column migration pointed at the existing migrations table.
func (migrationRecord) TableName() string {
	return "migrations"
}

// historyTable keeps SQLite bookkeeping in the database that persists after the session closes.
func historyTable(db *gorm.DB) string {
	if db.Dialector.Name() == "sqlite" {
		return "main.migrations"
	}
	return "migrations"
}

// ensureMigrationsTable creates the migration table and adds app metadata columns for older databases.
func ensureMigrationsTable(dbConn *gorm.DB) error {
	driver := dbConn.Dialector.Name()
	if driver == "postgres" || driver == "sqlite" {
		exists, err := hasHistory(dbConn)
		if err != nil {
			return err
		}
		if exists {
			return upgradeHistory(dbConn)
		}
	}
	var ddl string
	switch driver {
	case "postgres":
		ddl = `
CREATE TABLE IF NOT EXISTS migrations (
	id BIGSERIAL PRIMARY KEY,
	name VARCHAR(255) NOT NULL UNIQUE,
	app VARCHAR(255) NOT NULL DEFAULT 'app',
	connection VARCHAR(255) NOT NULL DEFAULT 'default',
	source_path VARCHAR(512) NOT NULL DEFAULT '',
	applied_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);`
	case "sqlite":
		ddl = `
CREATE TABLE IF NOT EXISTS main.migrations (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL UNIQUE,
	app TEXT NOT NULL DEFAULT 'app',
	connection TEXT NOT NULL DEFAULT 'default',
	source_path TEXT NOT NULL DEFAULT '',
	applied_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);`
	default:
		ddl = `
CREATE TABLE IF NOT EXISTS migrations (
	id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
	name VARCHAR(255) NOT NULL UNIQUE,
	app VARCHAR(255) NOT NULL DEFAULT 'app',
	connection VARCHAR(255) NOT NULL DEFAULT 'default',
	source_path VARCHAR(512) NOT NULL DEFAULT '',
	applied_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);`
	}
	if err := dbConn.Exec(ddl).Error; err != nil {
		return fmt.Errorf("failed to create migrations table: %w", err)
	}
	if driver != "mysql" {
		return nil
	}
	if err := ensureMigrationColumn(dbConn, "app"); err != nil {
		return err
	}
	if err := ensureMigrationColumn(dbConn, "connection"); err != nil {
		return err
	}
	if err := ensureMigrationColumn(dbConn, "source_path"); err != nil {
		return err
	}

	return nil
}

// upgradeHistory adds metadata to the same table the runner uses for preview and history writes.
func upgradeHistory(db *gorm.DB) error {
	query := `SELECT attname AS name FROM pg_attribute WHERE attrelid = 'migrations'::regclass
AND attname IN ('app', 'connection', 'source_path') AND NOT attisdropped`
	if db.Dialector.Name() == "sqlite" {
		// An application table can shadow the table-valued pragma_table_info function.
		query = "PRAGMA main.table_info(migrations)"
	}
	var columns []struct{ Name string }
	if err := db.Raw(query).Scan(&columns).Error; err != nil {
		return err
	}
	present := make(map[string]bool, len(columns))
	for _, column := range columns {
		present[strings.ToLower(column.Name)] = true
	}
	for _, column := range []string{"app", "connection", "source_path"} {
		if present[column] {
			continue
		}
		if err := db.Exec("ALTER TABLE " + historyTable(db) + " ADD COLUMN " + column + " TEXT").Error; err != nil {
			return fmt.Errorf("failed to add migrations.%s: %w", column, err)
		}
	}
	return nil
}

// ensureMigrationColumn adds a metadata column only when an existing migration table is missing it.
func ensureMigrationColumn(dbConn *gorm.DB, column string) error {
	if dbConn.Migrator().HasColumn("migrations", column) {
		return nil
	}
	if err := dbConn.Migrator().AddColumn(&migrationRecord{}, column); err != nil {
		return fmt.Errorf("failed to add migrations.%s: %w", column, err)
	}
	return nil
}

// plannedChange carries the exact history row to remove on rollback.
type plannedChange struct {
	Change
	historyID uint
}

// pendingChanges reconciles the entire stream before any DDL can commit.
func pendingChanges(db *gorm.DB, changes []Change, opts Options) ([]plannedChange, error) {
	stream := opts.Stream
	if stream.App == "" && stream.Connection == "" && len(changes) > 0 {
		stream.App, stream.Connection = changes[0].app, changes[0].connection
	}
	app, conn := normalizeAppName(stream.App), normalizeConnectionName(stream.Connection)
	var eligible []Change
	byName := make(map[string]Change)
	for _, change := range changes {
		if change.app != app || change.connection != conn {
			return nil, fmt.Errorf("migration %s belongs to %s/%s, expected %s/%s", change.name, change.app, change.connection, app, conn)
		}
		if scoped, ok := change.migration.(schema.DialectMigration); ok && !scoped.AppliesTo(db.Dialector.Name()) {
			continue
		}
		if _, exists := byName[change.name]; exists {
			return nil, fmt.Errorf("duplicate migration %s in %s/%s", change.name, app, conn)
		}
		byName[change.name] = change
		eligible = append(eligible, change)
	}

	// Previews also read history created before migrations recorded their stream ownership.
	var history []struct {
		ID                    uint
		Name, App, Connection string
	}
	exists := true
	if opts.Preview {
		var err error
		exists, err = hasHistory(db)
		if err != nil {
			return nil, err
		}
	}
	if exists {
		fields := "*"
		if db.Dialector.Name() == "postgres" {
			fields = "id, name, app, connection"
			if opts.Preview {
				// Keep the prepared result type stable across an in-place history upgrade.
				fields = "id, name, to_jsonb(migrations)->>'app' AS app, to_jsonb(migrations)->>'connection' AS connection"
			}
		}
		if err := db.Table(historyTable(db)).Select(fields).Order("id DESC").Scan(&history).Error; err != nil {
			return nil, err
		}
	}
	var ordered []plannedChange
	for _, row := range history {
		change, found := byName[row.Name]
		owner, connection := normalizeAppName(row.App), normalizeConnectionName(row.Connection)
		if owner != app || connection != conn {
			if found {
				return nil, fmt.Errorf("migration %s is recorded for %s/%s on this database and also declared by %s/%s", row.Name, owner, connection, app, conn)
			}
			continue
		}
		if !found {
			return nil, fmt.Errorf("applied migration %s in %s/%s is missing from the %s catalog; restore its original migration before continuing", row.Name, app, conn, db.Dialector.Name())
		}
		if opts.Rollback {
			ordered = append(ordered, plannedChange{Change: change, historyID: row.ID})
		}
		delete(byName, row.Name)
	}
	if !opts.Rollback {
		for _, change := range eligible {
			if _, pending := byName[change.name]; pending {
				ordered = append(ordered, plannedChange{Change: change})
			}
		}
	}
	if opts.Step > 0 && opts.Step < len(ordered) {
		ordered = ordered[:opts.Step]
	}
	return ordered, nil
}
