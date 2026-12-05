package backup

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	"github.com/goforj/env/v2"
)

// CreateCmd creates a native database backup set.
type CreateCmd struct {
	Resources   []string `name:"resources" help:"Exact db.<name> or storage.<name> resources (comma-separated)"`
	CopyObjects bool     `name:"copy-objects" help:"Copy S3 object contents instead of recording only an inventory"`
	MaxBytes    int64    `name:"max-bytes" help:"Maximum total artifact bytes for explicitly selected resources"`
	Path        string   `name:"to" help:"Backup directory" default:".goforj/backups"`
	Resource    string   `help:"Optional database connection name"`
	Portable    bool     `help:"Create a database-neutral portable archive"`
}

// NewCreateCmd creates a native backup creation command.
func NewCreateCmd() *CreateCmd { return &CreateCmd{Path: DefaultPath()} }

// Signature defines CLI metadata for the backup creation command.
func (*CreateCmd) Signature() string {
	return `name:"backup:create" help:"Create a native database backup"`
}

// Run creates and reports a native backup set.
func (c *CreateCmd) Run() error {
	if c.Portable && (len(c.Resources) > 0 || c.CopyObjects || c.MaxBytes != 0) {
		return fmt.Errorf("portable backups do not accept native selection options")
	}
	if c.Portable {
		connection, err := ConnectionForResource(context.Background(), normalizeResourceName(c.Resource))
		if err != nil {
			return err
		}
		sqlConnection, err := OpenSQLConnection(context.Background(), connection)
		if err != nil {
			return err
		}
		defer sqlConnection.DB.Close()
		tables, err := ListTables(context.Background(), sqlConnection.DB, sqlConnection.Dialect)
		if err != nil {
			return err
		}
		migrationFingerprint, err := ProjectMigrationFingerprint(".")
		if err != nil {
			return err
		}
		dir := filepath.Join(c.Path, "portable-"+time.Now().UTC().Format("20060102T150405Z"))
		archive, err := NewPortableService().Create(context.Background(), dir, sqlConnection.DB, sqlConnection.Dialect, tables, migrationFingerprint)
		if err != nil {
			return err
		}
		if err := uploadCompletedBackup(context.Background(), dir); err != nil {
			return err
		}
		fmt.Printf("portable backup complete %s (%d tables)\n", dir, len(archive.Tables))
		return nil
	}
	if len(c.Resources) > 0 && (c.Resource != "" || c.Portable) {
		return fmt.Errorf("--resources cannot be combined with --resource or --portable")
	}
	var backup CreatedBackup
	var err error
	if len(c.Resources) > 0 {
		backup, err = NewService().CreateSelected(context.Background(), c.Path, CreateOptions{Resources: c.Resources, CopyObjects: c.CopyObjects, MaxBytes: c.MaxBytes})
	} else {
		if c.CopyObjects || c.MaxBytes != 0 {
			return fmt.Errorf("--copy-objects and --max-bytes require --resources")
		}
		backup, err = NewService().Create(context.Background(), c.Path, c.Resource)
	}
	if err != nil {
		return err
	}
	if err := uploadCompletedBackup(context.Background(), backup.Directory); err != nil {
		return err
	}
	fmt.Printf("backup complete %s (%d resources)\n", backup.Directory, len(backup.Manifest.Resources))
	return nil
}

// uploadCompletedBackup publishes a verified backup when a remote repository is configured.
func uploadCompletedBackup(ctx context.Context, dir string) error {
	repository, err := ConfiguredBackupRepository(ctx)
	if err != nil {
		return err
	}
	if repository == nil {
		return nil
	}
	if _, err := NewService().Verify(dir); err != nil {
		return fmt.Errorf("verify backup before repository upload: %w", err)
	}
	if err := repository.Upload(ctx, filepath.Base(dir), dir); err != nil {
		return fmt.Errorf("upload backup repository: %w", err)
	}
	return nil
}

// DefaultPath returns the configured backup path or the framework default.
func DefaultPath() string {
	return env.Get("BACKUP_PATH", ".goforj/backups")
}
