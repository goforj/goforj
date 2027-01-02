package dbscaffold

import (
	"os"
	"path/filepath"
	"testing"
)

// TestDetect distinguishes the Project's public types from modules imported by adapters.
func TestDetect(t *testing.T) {
	for _, tc := range []struct {
		name, imports, catalog, requirements string
		fallback, want                       Library
	}{
		{"fresh", "", "", "", Database, Database},
		{"older maker", "", "", "", Standalone, Standalone},
		{"standalone pin", "", "", "require goforj.dev/orm v0.14.1", Database, Standalone},
		{"indirect", "", "", "require goforj.dev/orm v0.14.1 // indirect", Database, Database},
		{"two pins", "", "", "require goforj.dev/orm v0.14.1\nrequire goforj.dev/database v0.1.0", Standalone, Database},
		{"adapter", `import "goforj.dev/database/orm"`, "", "require goforj.dev/orm v0.14.1", Standalone, Database},
		{"old resource", `import db "goforj.dev/orm"`, "", "require goforj.dev/database v0.1.0", Database, Standalone},
		{"existing catalog", "", `import "goforj.dev/migrate"`, "", Database, Standalone},
		{"new catalog", "", `import "goforj.dev/database/migrate"`, "", Standalone, Database},
		{"unrelated", `import "database/sql"`, "", "", Database, Database},
		{"conflict", `import "goforj.dev/database/orm"`, `import "goforj.dev/migrate"`, "", Database, ""},
		{"bad import", `import "incomplete`, "", "", Database, ""},
		{"bad module", "", "", "require (", Database, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for name, data := range map[string]string{"internal/resources/database/connections.go": tc.imports, "migrations/migration_catalog_gen.go": tc.catalog, "go.mod": tc.requirements} {
				if data == "" {
					continue
				}
				if name == "go.mod" {
					data = "module example.com/app\n" + data + "\n"
				} else {
					data = "package fixture\n" + data + "\n"
				}
				path := filepath.Join(root, name)
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			got, err := Detect(root, tc.fallback)
			if got != tc.want || (err != nil) != (tc.want == "") {
				t.Fatalf("got %q, %v, want %q", got, err, tc.want)
			}
		})
	}
}

// TestDetectCommandImports distinguishes the route planner from the migration executor.
func TestDetectCommandImports(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "migrations"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, pkg := range map[string]string{
		"migrations.go":           "goforj.dev/migrate",
		"migrate_rollback_cmd.go": "goforj.dev/database/migrate",
	} {
		if err := os.WriteFile(filepath.Join(root, "migrations", name), []byte("package migrations\nimport \""+pkg+"\"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	lib, err := Detect(root, Standalone)
	if err != nil || lib != Database || lib.PGX() != "goforj.dev/database/plugins/pgx" || Standalone.PGX() != "goforj.dev/orm/plugins/pgx" {
		t.Fatalf("selected %q, %v", lib, err)
	}
}

// TestDetectUnreadableModule prevents a failed manifest read from silently choosing the default.
func TestDetectUnreadableModule(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "go.mod"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := Detect(root, Database); err == nil {
		t.Fatal("accepted a directory as go.mod")
	}
}
