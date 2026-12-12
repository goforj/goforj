// Package backupcli owns the backup command grammar shared with the optional driver executable.
package backupcli

import (
	"context"
	"os"

	"goforj.dev/env/v2"
	"goforj.dev/internal/companion"
)

// DefaultPath honors the active App's backup directory.
func DefaultPath() string { return env.Get("BACKUP_PATH", ".goforj/backups") }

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

// Run delegates the parsed create request to the driver process.
func (c *CreateCmd) Run() error {
	return companion.Run(context.Background(), "backup", "create", c, os.Stdout)
}

// ListCmd lists completed manifest-backed backup sets.
type ListCmd struct {
	Path string `help:"Backup directory" default:".goforj/backups"`
}

// NewListCmd creates a backup list command.
func NewListCmd() *ListCmd { return &ListCmd{Path: DefaultPath()} }

// Signature defines CLI metadata for the backup list command.
func (*ListCmd) Signature() string { return `name:"backup:list" help:"List database backups"` }

// Run delegates the parsed list request to the driver process.
func (c *ListCmd) Run() error {
	return companion.Run(context.Background(), "backup", "list", c, os.Stdout)
}

// PlanCmd prints the native backup plan for configured database connections.
type PlanCmd struct {
	Resource string `help:"Optional database connection name"`
	JSON     bool   `help:"Print machine-readable JSON"`
}

// NewPlanCmd creates a backup plan command.
func NewPlanCmd() *PlanCmd { return &PlanCmd{} }

// Signature defines CLI metadata for the backup plan command.
func (*PlanCmd) Signature() string { return `name:"backup:plan" help:"Show the database backup plan"` }

// Run delegates the parsed plan request to the driver process.
func (c *PlanCmd) Run() error {
	return companion.Run(context.Background(), "backup", "plan", c, os.Stdout)
}

// PruneCmd removes older completed backup sets.
type PruneCmd struct {
	Path   string `help:"Backup directory" default:".goforj/backups"`
	Keep   int    `help:"Number of completed backups to retain" default:"14"`
	DryRun bool   `help:"Print removals without deleting"`
}

// NewPruneCmd creates a backup prune command.
func NewPruneCmd() *PruneCmd { return &PruneCmd{Path: DefaultPath()} }

// Signature defines CLI metadata for the backup prune command.
func (*PruneCmd) Signature() string { return `name:"backup:prune" help:"Prune old database backups"` }

// Run delegates the parsed prune request to the driver process.
func (c *PruneCmd) Run() error {
	return companion.Run(context.Background(), "backup", "prune", c, os.Stdout)
}

// RestoreCmd restores a native backup set into its matching database drivers.
type RestoreCmd struct {
	PrepareTargets bool   `name:"prepare-targets" help:"Create missing selected S3 target buckets before a confirmed restore"`
	From           string `name:"from" required:"" help:"Backup set directory"`
	Resource       string `help:"Optional database connection name"`
	Portable       bool   `help:"Restore a database-neutral portable archive"`
	TargetDriver   string `help:"Target SQL driver for portable restore"`
	DryRun         bool   `help:"Print the restore plan without changing data"`
	Confirm        string `help:"Type restore-production to confirm destructive restore"`
}

// NewRestoreCmd creates a native backup restore command.
func NewRestoreCmd() *RestoreCmd { return &RestoreCmd{} }

// Signature defines CLI metadata for the backup restore command.
func (*RestoreCmd) Signature() string {
	return `name:"backup:restore" help:"Restore a native database backup"`
}

// Run delegates the parsed restore request to the driver process.
func (c *RestoreCmd) Run() error {
	return companion.Run(context.Background(), "backup", "restore", c, os.Stdout)
}

// StatusCmd reports the freshness of the newest local backup.
type StatusCmd struct {
	Path string `help:"Backup directory" default:".goforj/backups"`
}

// NewStatusCmd creates a backup status command.
func NewStatusCmd() *StatusCmd { return &StatusCmd{Path: DefaultPath()} }

// Signature defines CLI metadata for the backup status command.
func (*StatusCmd) Signature() string { return `name:"backup:status" help:"Show backup freshness"` }

// Run delegates the parsed status request to the driver process.
func (c *StatusCmd) Run() error {
	return companion.Run(context.Background(), "backup", "status", c, os.Stdout)
}

// VerifyCmd verifies a backup set and all referenced artifact checksums.
type VerifyCmd struct {
	From string `name:"from" required:"" help:"Backup set directory"`
}

// NewVerifyCmd creates a backup verification command.
func NewVerifyCmd() *VerifyCmd { return &VerifyCmd{} }

// Signature defines CLI metadata for the backup verification command.
func (*VerifyCmd) Signature() string { return `name:"backup:verify" help:"Verify a database backup"` }

// Run delegates the parsed verify request to the driver process.
func (c *VerifyCmd) Run() error {
	return companion.Run(context.Background(), "backup", "verify", c, os.Stdout)
}
