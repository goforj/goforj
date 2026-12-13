// Package backupcli owns the backup command grammar shared with the optional driver executable.
package backupcli

import (
	"context"
	"os"

	"goforj.dev/command"
	"goforj.dev/env/v3"
	"goforj.dev/internal/companion"
)

// DefaultPath honors the active App's backup directory.
func DefaultPath() string { return env.Get("BACKUP_PATH", ".goforj/backups") }

// CreateCmd creates a native database backup set.
type CreateCmd struct {
	Resources   []string
	CopyObjects bool
	MaxBytes    int64
	Path        string
	Resource    string
	Portable    bool
}

// NewCreateCmd creates a native backup creation command.
func NewCreateCmd() *CreateCmd { return &CreateCmd{Path: DefaultPath()} }

// Signature defines CLI metadata for the backup creation command.
func (c *CreateCmd) Signature(spec *command.Command) {
	spec.Define("backup:create", "Create a native database backup")
	spec.Flag(&c.Resources).Help("Exact db.<name> or storage.<name> resources (comma-separated)")
	spec.Flag(&c.CopyObjects).Help("Copy S3 object contents instead of recording only an inventory")
	spec.Flag(&c.MaxBytes).Help("Maximum total artifact bytes for explicitly selected resources")
	spec.Flag(&c.Path).Name("to").Help("Backup directory").Default(".goforj/backups")
	spec.Flag(&c.Resource).Help("Optional database connection name")
	spec.Flag(&c.Portable).Help("Create a database-neutral portable archive")
}

// Run delegates the parsed create request to the driver process.
func (c *CreateCmd) Run() error {
	return companion.Run(context.Background(), "backup", "create", c, os.Stdout)
}

// ListCmd lists completed manifest-backed backup sets.
type ListCmd struct {
	Path string
}

// NewListCmd creates a backup list command.
func NewListCmd() *ListCmd { return &ListCmd{Path: DefaultPath()} }

// Signature defines CLI metadata for the backup list command.
func (c *ListCmd) Signature(spec *command.Command) {
	spec.Define("backup:list", "List database backups")
	spec.Flag(&c.Path).Help("Backup directory").Default(".goforj/backups")
}

// Run delegates the parsed list request to the driver process.
func (c *ListCmd) Run() error {
	return companion.Run(context.Background(), "backup", "list", c, os.Stdout)
}

// PlanCmd prints the native backup plan for configured database connections.
type PlanCmd struct {
	Resource string
	JSON     bool
}

// NewPlanCmd creates a backup plan command.
func NewPlanCmd() *PlanCmd { return &PlanCmd{} }

// Signature defines CLI metadata for the backup plan command.
func (c *PlanCmd) Signature(spec *command.Command) {
	spec.Define("backup:plan", "Show the database backup plan")
	spec.Flag(&c.Resource).Help("Optional database connection name")
	spec.Flag(&c.JSON).Help("Print machine-readable JSON")
}

// Run delegates the parsed plan request to the driver process.
func (c *PlanCmd) Run() error {
	return companion.Run(context.Background(), "backup", "plan", c, os.Stdout)
}

// PruneCmd removes older completed backup sets.
type PruneCmd struct {
	Path   string
	Keep   int
	DryRun bool
}

// NewPruneCmd creates a backup prune command.
func NewPruneCmd() *PruneCmd { return &PruneCmd{Path: DefaultPath()} }

// Signature defines CLI metadata for the backup prune command.
func (c *PruneCmd) Signature(spec *command.Command) {
	spec.Define("backup:prune", "Prune old database backups")
	spec.Flag(&c.Path).Help("Backup directory").Default(".goforj/backups")
	spec.Flag(&c.Keep).Help("Number of completed backups to retain").Default(14)
	spec.Flag(&c.DryRun).Help("Print removals without deleting")
}

// Run delegates the parsed prune request to the driver process.
func (c *PruneCmd) Run() error {
	return companion.Run(context.Background(), "backup", "prune", c, os.Stdout)
}

// RestoreCmd restores a native backup set into its matching database drivers.
type RestoreCmd struct {
	PrepareTargets bool
	From           string
	Resource       string
	Portable       bool
	TargetDriver   string
	DryRun         bool
	Confirm        string
}

// NewRestoreCmd creates a native backup restore command.
func NewRestoreCmd() *RestoreCmd { return &RestoreCmd{} }

// Signature defines CLI metadata for the backup restore command.
func (c *RestoreCmd) Signature(spec *command.Command) {
	spec.Define("backup:restore", "Restore a native database backup")
	spec.Flag(&c.PrepareTargets).Help("Create missing selected S3 target buckets before a confirmed restore")
	spec.Flag(&c.From).Required().Help("Backup set directory")
	spec.Flag(&c.Resource).Help("Optional database connection name")
	spec.Flag(&c.Portable).Help("Restore a database-neutral portable archive")
	spec.Flag(&c.TargetDriver).Help("Target SQL driver for portable restore")
	spec.Flag(&c.DryRun).Help("Print the restore plan without changing data")
	spec.Flag(&c.Confirm).Help("Type restore-production to confirm destructive restore")
}

// Run delegates the parsed restore request to the driver process.
func (c *RestoreCmd) Run() error {
	return companion.Run(context.Background(), "backup", "restore", c, os.Stdout)
}

// StatusCmd reports the freshness of the newest local backup.
type StatusCmd struct {
	Path string
}

// NewStatusCmd creates a backup status command.
func NewStatusCmd() *StatusCmd { return &StatusCmd{Path: DefaultPath()} }

// Signature defines CLI metadata for the backup status command.
func (c *StatusCmd) Signature(spec *command.Command) {
	spec.Define("backup:status", "Show backup freshness")
	spec.Flag(&c.Path).Help("Backup directory").Default(".goforj/backups")
}

// Run delegates the parsed status request to the driver process.
func (c *StatusCmd) Run() error {
	return companion.Run(context.Background(), "backup", "status", c, os.Stdout)
}

// VerifyCmd verifies a backup set and all referenced artifact checksums.
type VerifyCmd struct {
	From string
}

// NewVerifyCmd creates a backup verification command.
func NewVerifyCmd() *VerifyCmd { return &VerifyCmd{} }

// Signature defines CLI metadata for the backup verification command.
func (c *VerifyCmd) Signature(spec *command.Command) {
	spec.Define("backup:verify", "Verify a database backup")
	spec.Flag(&c.From).Required().Help("Backup set directory")
}

// Run delegates the parsed verify request to the driver process.
func (c *VerifyCmd) Run() error {
	return companion.Run(context.Background(), "backup", "verify", c, os.Stdout)
}
