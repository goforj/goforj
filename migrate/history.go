package migrate

import (
	"fmt"
	"time"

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

// ensureMigrationsTable creates the migration table and adds app metadata columns for older databases.
func ensureMigrationsTable(dbConn *gorm.DB) error {
	driver := dbConn.Dialector.Name()
	ddl := ""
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
CREATE TABLE IF NOT EXISTS migrations (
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
