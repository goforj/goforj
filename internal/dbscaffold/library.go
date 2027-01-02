package dbscaffold

import (
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/mod/modfile"
)

// Library identifies the runtime whose Go types the Project's database resources expose.
type Library string

const (
	// Version keeps the runtime, generator and driver adapters on one release.
	Version = "v0.1.0"
	// Standalone preserves existing Projects that use the original ORM module.
	Standalone Library = "goforj.dev/orm"
	// Database shares one module across queries, models, schema changes and migrations.
	Database Library = "goforj.dev/database"
)

// ORM returns the import used by model bindings and connection accessors.
func (lib Library) ORM() string {
	if lib == Database {
		return string(Database) + "/orm"
	}
	return string(Standalone)
}

// PGX returns the optional driver adapter compiled for this runtime.
func (lib Library) PGX() string { return string(lib) + "/plugins/pgx" }

// Schema returns the editor used by migration methods in this Project.
func (lib Library) Schema() string {
	if lib == Database {
		return string(Database) + "/schema"
	}
	return "goforj.dev/schema"
}

// Migrate returns the owner of the registered migration sets.
func (lib Library) Migrate() string {
	if lib == Database {
		return string(Database) + "/migrate"
	}
	return "goforj.dev/migrate"
}

// Unified distinguishes the database release from the standalone ORM in templates.
func (lib Library) Unified() bool { return lib == Database }

// Detect gives the installed resource and migration catalog precedence over
// go.mod. Auth adapters may bring both modules into an otherwise new Project.
func Detect(root string, fallback Library) (Library, error) {
	var selected Library
	// migrations.go uses framework App routing for both runtimes.
	for _, rel := range []string{
		"internal/resources/database/connections.go",
		"internal/resources/database/orm.go",
		"migrations/migration_catalog_gen.go",
		"migrations/migrate_cmd.go",
		"migrations/migrate_rollback_cmd.go",
	} {
		file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(root, rel), nil, parser.ImportsOnly)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("inspect database imports in %s: %w", rel, err)
		}
		for _, spec := range file.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return "", fmt.Errorf("inspect database import in %s: %w", rel, err)
			}
			var lib Library
			switch path {
			case Standalone.ORM(), Standalone.Migrate():
				lib = Standalone
			case Database.ORM(), Database.Migrate():
				lib = Database
			default:
				continue
			}
			if selected != "" && selected != lib {
				return "", fmt.Errorf("database resources and the migration catalog use both %s and %s, align their imports before regenerating", Standalone, Database)
			}
			selected = lib
		}
	}
	if selected != "" {
		return selected, nil
	}
	path := filepath.Join(root, "go.mod")
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return fallback, nil
	}
	if err != nil {
		return "", err
	}
	file, err := modfile.ParseLax(path, data, nil)
	if err != nil {
		return "", err
	}
	for _, dep := range file.Require {
		if dep.Indirect {
			continue
		}
		switch Library(dep.Mod.Path) {
		case Database:
			return Database, nil
		case Standalone:
			fallback = Standalone
		}
	}
	return fallback, nil
}
