package makecmd

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"goforj.dev/command"
	"goforj.dev/console"
	"goforj.dev/internal/migrationpath"
	"goforj.dev/makecmd/internal/maker"
	"goforj.dev/schema/migrationfile"
	"goforj.dev/str/v3"
)

// MigrationCmd creates a Go migration in the active App and connection.
type MigrationCmd struct {
	Name          string
	Connection    string
	Remove        bool
	DryRun        bool
	Diff          bool
	Open          bool
	NoOpen        bool
	MakeOpen      string
	EditorCommand string
}

// Define exposes make:migration as preboot metadata because migrations can be scaffolded before DB startup.
func (c *MigrationCmd) Define(cmd *command.Command) {
	cmd.Name("make:migration").Summary("Create a new migration")
	cmd.Description(c.Help())
	cmd.Arg(&c.Name).Help("Name of the migration (e.g. AddUsersTable)")
	cmd.Flag(&c.Connection).Help("Database connection name").Default("default")
	cmd.Flag(&c.Remove).Help("Remove migration files matching this name instead of creating them.")
	cmd.Flag(&c.DryRun).Help("Preview creation or removal without writing files.")
	cmd.Flag(&c.Diff).Help("Preview creation with source changes without writing files.")
	cmd.Flag(&c.Open).Short('o').Help("Open the generated migration in your editor.")
	cmd.Flag(&c.NoOpen).Help("Do not open the generated migration, even when FORJ_MAKE_OPEN would.")
	cmd.Flag(&c.MakeOpen).Env("FORJ_MAKE_OPEN").Default("never").Hidden()
	cmd.Flag(&c.EditorCommand).Name("editor").Env("FORJ_EDITOR").Hidden()
}

// Preboot marks a command that can run before services are wired.
func (*MigrationCmd) Preboot() {}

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
	if c.Diff && c.Remove {
		return fmt.Errorf("--diff is only supported for creation")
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
	if c.DryRun || c.Diff {
		return c.previewMigration(module, connName, baseName, str.Of(snake).Pascal().String())
	}
	openPath, err := migrationfile.Create("migrations", module, maker.ActiveAppName(), connName, baseName, str.Of(snake).Pascal().String())
	if err != nil {
		return err
	}
	printMakerResult("Created", "Migration "+snake,
		makerDetail("File", openPath),
		makerDetail("Connection", connName),
	)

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

// previewMigration isolates the catalog lock and generated streams from the Project.
// Only Go sources participate in the catalog, so no database or Project configuration is copied.
func (c *MigrationCmd) previewMigration(module, connection, id, typeName string) error {
	// Snapshot once so the diff uses the same inputs as catalog generation, even if TMPDIR is inside migrations.
	plan := makerPlan{originals: make(map[string]fileState)}
	err := filepath.WalkDir("migrations", func(path string, d fs.DirEntry, err error) error {
		if path == "migrations" && os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("cannot preview linked migration path %s", path)
		}
		if d.IsDir() || filepath.Ext(path) != ".go" {
			return nil
		}
		_, err = plan.read(path)
		return err
	})
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "forj-migration-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	root := filepath.Join(tmp, "migrations")
	for path, source := range plan.originals {
		dest := filepath.Join(tmp, path)
		if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
			return err
		}
		if err := os.WriteFile(dest, source.data, 0600); err != nil {
			return err
		}
	}
	if _, err := migrationfile.Create(root, module, maker.ActiveAppName(), connection, id, typeName); err != nil {
		return err
	}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		dest, err := filepath.Rel(tmp, path)
		if err != nil {
			return err
		}
		if _, exists := plan.originals[dest]; !exists {
			plan.originals[dest] = fileState{}
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return plan.stage(dest, data)
	})
	if err != nil {
		return err
	}
	return plan.preview("Migration · "+c.Name, c.Diff)
}
