package makecmd

import (
	"fmt"
	"path/filepath"
	"time"

	"goforj.dev/console"
	"goforj.dev/str/v3"

	"goforj.dev/internal/migrationpath"
	"goforj.dev/makecmd/internal/maker"
	"goforj.dev/schema/migrationfile"
)

// MigrationCmd creates a Go migration in the active App and connection.
type MigrationCmd struct {
	Name          string `arg:"" help:"Name of the migration (e.g. AddUsersTable)"`
	Connection    string `help:"Database connection name" default:"default"`
	Remove        bool   `help:"Remove migration files matching this name instead of creating them."`
	DryRun        bool   `name:"dry-run" help:"Preview remove changes without writing files."`
	Open          bool   `short:"o" help:"Open the generated migration in your editor."`
	NoOpen        bool   `name:"no-open" help:"Do not open the generated migration, even when FORJ_MAKE_OPEN would."`
	MakeOpen      string `name:"make-open" env:"FORJ_MAKE_OPEN" default:"never" hidden:""`
	EditorCommand string `name:"editor" env:"FORJ_EDITOR" hidden:""`
}

// Signature exposes make:migration as preboot metadata because migrations can be scaffolded before DB startup.
func (*MigrationCmd) Signature() string {
	return `name:"make:migration" help:"Create a new migration" goforj:"preboot"`
}

// NewMigrationCmd keeps migration generation dependency-free so every generated app can create migrations.
func NewMigrationCmd() *MigrationCmd {
	return &MigrationCmd{}
}

// Help shows the direct migration examples that work through both forj delegation and built app binaries.
func (*MigrationCmd) Help() string {
	return maker.CommandExamples(
		maker.CommandExample("make:migration", "create_users"),
		maker.CommandExample("make:migration", "create_users", "--connection", "default"),
	)
}

// Run creates one editable migration and links its stream on first use.
func (c *MigrationCmd) Run() error {
	if c.DryRun && !c.Remove {
		return errCreateDryRun
	}
	if c.Remove {
		return c.remove()
	}
	if err := maker.ValidateGeneratedFileOpenFlags(c.Open, c.NoOpen); err != nil {
		return err
	}

	name := str.Of(c.Name).TrimSpace().String()
	if name == "" {
		return fmt.Errorf("migration name cannot be empty")
	}

	timestamp := migrationTimestamp(time.Now())
	snake := str.Of(name).Snake().String()
	baseName := fmt.Sprintf("%s_%s", timestamp, snake)

	connName := str.Of(c.Connection).TrimSpace().ToLower().String()
	if connName == "" {
		connName = "default"
	}

	module, err := getGoModuleName()
	if err != nil {
		return err
	}
	openPath, err := migrationfile.Create("migrations", module, maker.ActiveAppName(), connName, baseName, str.Of(snake).Pascal().String())
	if err != nil {
		return err
	}
	console.Successf("generated %s", openPath)

	return maker.MaybeOpenGeneratedFile(maker.GeneratedFileOpenOptions{
		Path:          openPath,
		Line:          1,
		Open:          c.Open,
		NoOpen:        c.NoOpen,
		Mode:          c.MakeOpen,
		EditorCommand: c.EditorCommand,
	})
}

// migrationTimestamp keeps migration ordering stable across developer and deployment timezones.
func migrationTimestamp(now time.Time) string {
	return now.UTC().Format("2006_01_02_150405")
}

// remove retires the selected source files and refreshes compiled registration.
func (c *MigrationCmd) remove() error {
	name := str.Of(c.Name).TrimSpace().String()
	if name == "" {
		return fmt.Errorf("migration name cannot be empty")
	}
	snake := str.Of(name).Snake().String()

	connName := str.Of(c.Connection).TrimSpace().ToLower().String()
	if connName == "" {
		connName = "default"
	}
	if !maker.AppNameIsSafe(connName) || !maker.AppNameIsSafe(maker.ActiveAppName()) {
		return fmt.Errorf("invalid migration stream %s/%s", maker.ActiveAppName(), connName)
	}
	migrationsDir := filepath.Join("migrations", filepath.FromSlash(migrationpath.Directory(maker.ActiveAppName(), connName)))

	module, err := getGoModuleName()
	if err != nil {
		return err
	}
	paths, err := migrationfile.Remove("migrations", module, migrationsDir, snake, c.DryRun)
	if err != nil {
		return err
	}
	for _, path := range paths {
		if c.DryRun {
			console.Infof("Would remove migration file: %s", path)
		} else {
			console.Successf("Removed migration file: %s", path)
		}
	}
	if len(paths) == 0 {
		console.Infof("No migration files found for %s in %s", snake, migrationsDir)
	}
	return nil
}
