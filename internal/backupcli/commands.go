// Package backupcli owns the backup command grammar shared with the optional driver executable.
package backupcli

import (
	"context"
	"fmt"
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

// Define declares CLI metadata for the backup creation command.
func (c *CreateCmd) Define(cmd *command.Command) {
	cmd.Description(checkoutHelp)
	cmd.Name("backup:create").Summary("Create a native database backup")
	cmd.Flag(&c.Resources).Help("Exact db.<name> or storage.<name> resources (comma-separated)")
	cmd.Flag(&c.CopyObjects).Help("Copy S3 object contents instead of recording only an inventory")
	cmd.Flag(&c.MaxBytes).Help("Maximum total artifact bytes for explicitly selected resources")
	cmd.Flag(&c.Path).Name("to").Help("Backup directory").Default(".goforj/backups")
	cmd.Flag(&c.Resource).Help("Optional database connection name")
	cmd.Flag(&c.Portable).Help("Create a database-neutral portable archive")
}

// Run delegates the parsed create request to the driver process.
func (c *CreateCmd) Run() error {
	return runBackup("create", c)
}

// ListCmd lists completed manifest-backed backup sets.
type ListCmd struct {
	Path string
}

// NewListCmd creates a backup list command.
func NewListCmd() *ListCmd { return &ListCmd{Path: DefaultPath()} }

// Define declares CLI metadata for the backup list command.
func (c *ListCmd) Define(cmd *command.Command) {
	cmd.Description(checkoutHelp)
	cmd.Name("backup:list").Summary("List database backups")
	cmd.Flag(&c.Path).Help("Backup directory").Default(".goforj/backups")
}

// Run delegates the parsed list request to the driver process.
func (c *ListCmd) Run() error {
	return runBackup("list", c)
}

// PlanCmd prints the native backup plan for configured database connections.
type PlanCmd struct {
	Resource string
	JSON     bool
}

// NewPlanCmd creates a backup plan command.
func NewPlanCmd() *PlanCmd { return &PlanCmd{} }

// Define declares CLI metadata for the backup plan command.
func (c *PlanCmd) Define(cmd *command.Command) {
	cmd.Description(checkoutHelp)
	cmd.Name("backup:plan").Summary("Show the database backup plan")
	cmd.Flag(&c.Resource).Help("Optional database connection name")
	cmd.Flag(&c.JSON).Help("Print machine-readable JSON")
}

// Run delegates the parsed plan request to the driver process.
func (c *PlanCmd) Run() error {
	return runBackup("plan", c)
}

// PruneCmd removes older completed backup sets.
type PruneCmd struct {
	Path   string
	Keep   int
	DryRun bool
}

// NewPruneCmd creates a backup prune command.
func NewPruneCmd() *PruneCmd { return &PruneCmd{Path: DefaultPath()} }

// Define declares CLI metadata for the backup prune command.
func (c *PruneCmd) Define(cmd *command.Command) {
	cmd.Description(checkoutHelp)
	cmd.Name("backup:prune").Summary("Prune old database backups")
	cmd.Flag(&c.Path).Help("Backup directory").Default(".goforj/backups")
	cmd.Flag(&c.Keep).Help("Number of completed backups to retain").Default(14)
	cmd.Flag(&c.DryRun).Help("Print removals without deleting")
}

// Run delegates the parsed prune request to the driver process.
func (c *PruneCmd) Run() error {
	return runBackup("prune", c)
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

// Define declares CLI metadata for the backup restore command.
func (c *RestoreCmd) Define(cmd *command.Command) {
	cmd.Description(checkoutHelp + "\n\nRestore writes to the database and storage targets configured by this checkout.\nCheck forj backup:plan and use --dry-run before a confirmed restore.")
	cmd.Name("backup:restore").Summary("Restore a native database backup")
	cmd.Flag(&c.PrepareTargets).Help("Create missing selected S3 target buckets before a confirmed restore")
	cmd.Flag(&c.From).Required().Help("Backup set directory")
	cmd.Flag(&c.Resource).Help("Optional database connection name")
	cmd.Flag(&c.Portable).Help("Restore a database-neutral portable archive")
	cmd.Flag(&c.TargetDriver).Help("Target SQL driver for portable restore")
	cmd.Flag(&c.DryRun).Help("Print the restore plan without changing data")
	cmd.Flag(&c.Confirm).Help("Type restore-production to confirm destructive restore")
}

// Run delegates the parsed restore request to the driver process.
func (c *RestoreCmd) Run() error {
	return runBackup("restore", c)
}

// StatusCmd reports the freshness of the newest local backup.
type StatusCmd struct {
	Path string
}

// NewStatusCmd creates a backup status command.
func NewStatusCmd() *StatusCmd { return &StatusCmd{Path: DefaultPath()} }

// Define declares CLI metadata for the backup status command.
func (c *StatusCmd) Define(cmd *command.Command) {
	cmd.Description(checkoutHelp)
	cmd.Name("backup:status").Summary("Show backup freshness")
	cmd.Flag(&c.Path).Help("Backup directory").Default(".goforj/backups")
}

// Run delegates the parsed status request to the driver process.
func (c *StatusCmd) Run() error {
	return runBackup("status", c)
}

// VerifyCmd verifies a backup set and all referenced artifact checksums.
type VerifyCmd struct {
	From string
}

// NewVerifyCmd creates a backup verification command.
func NewVerifyCmd() *VerifyCmd { return &VerifyCmd{} }

// Define declares CLI metadata for the backup verification command.
func (c *VerifyCmd) Define(cmd *command.Command) {
	cmd.Description(checkoutHelp)
	cmd.Name("backup:verify").Summary("Verify a database backup")
	cmd.Flag(&c.From).Required().Help("Backup set directory")
}

// Run delegates the parsed verify request to the driver process.
func (c *VerifyCmd) Run() error {
	return runBackup("verify", c)
}

// checkoutHelp distinguishes resource configuration from the personal runtime selection.
const checkoutHelp = `Framework backup commands use this checkout's App configuration and environment.
The personal target selected with forj use does not select backup resources.
Configured databases and storage may be remote. Check forj backup:plan before
creating or restoring backups. Backup paths also use this checkout's configuration.`

// runBackup identifies the configuration before a companion can read or change resources.
func runBackup(operation string, request any) error {
	fmt.Fprintln(os.Stderr, "backup:"+operation+": using checkout App configuration and environment; the personal deployment selection does not apply.")
	if operation == "restore" {
		fmt.Fprintln(os.Stderr, "Restore targets are the databases and storage configured by this checkout. Check backup:plan and --dry-run first.")
	}
	return companion.Run(context.Background(), "backup", operation, request, os.Stdout)
}
