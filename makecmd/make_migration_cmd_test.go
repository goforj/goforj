package makecmd

import (
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/goforj/goforj/makecmd/internal/makertest"
)

func TestMigrationCmdRemoveDeletesMatchingMigrationFiles(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	makertest.WriteFile(t, "go.mod", "module example.com/app\n")

	path := filepath.Join("migrations", "app", "default", "2026_01_01_000001_create_widgets.go")
	other := filepath.Join("migrations", "app", "default", "2026_01_01_000002_create_accounts.go")
	makertest.WriteFile(t, path, "package migrations")
	makertest.WriteFile(t, other, "package migrations")
	if err := (&MigrationCmd{Name: "create_widgets", Remove: true}).Run(); err != nil {
		t.Fatal(err)
	}
	makertest.AssertMissing(t, path)
	makertest.AssertContains(t, other, []string{"package migrations"})
}

func TestMigrationCmdUsesActiveApp(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	makertest.WriteFile(t, "go.mod", "module example.com/app\n")
	t.Setenv("FORJ_APP", "billing")
	t.Setenv("DB_DRIVER", "sqlite")

	cmd := &MigrationCmd{Name: "create_invoices", Connection: "ledger", NoOpen: true}
	if err := cmd.Run(); err != nil {
		t.Fatalf("create app migration: %v", err)
	}

	makertest.AssertGlob(t, filepath.Join("migrations", "billing", "ledger", "*create_invoices.go"))
}

func TestMigrationCmdUsesDefaultStreamInNewProject(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	makertest.WriteFile(t, "go.mod", "module example.com/app\n")
	t.Setenv("DB_DRIVER", "sqlite")

	cmd := &MigrationCmd{Name: "create_widgets", NoOpen: true}
	if err := cmd.Run(); err != nil {
		t.Fatalf("create app migration: %v", err)
	}

	makertest.AssertGlob(t, filepath.Join("migrations", "app", "default", "*create_widgets.go"))
}

// TestMigrationTimestampUsesUTC verifies migration filenames sort consistently across developer locations.
func TestMigrationTimestampUsesUTC(t *testing.T) {
	local := time.Date(2026, time.January, 2, 0, 30, 45, 0, time.FixedZone("UTC+2", 2*60*60))
	if got := migrationTimestamp(local); got != "2026_01_01_223045" {
		t.Fatalf("migrationTimestamp() = %q, want UTC timestamp", got)
	}
}

// TestMigrationCmdReservedStreamPaths keeps Go import rules out of user-facing stream names.
func TestMigrationCmdReservedStreamPaths(t *testing.T) {
	for _, tc := range []struct{ app, conn, dir string }{
		{"vendor", "internal", "vendor.migrations/internal.migrations"},
		{"internal", "vendor", "internal/vendor"},
	} {
		t.Run(tc.dir, func(t *testing.T) {
			t.Chdir(t.TempDir())
			t.Setenv("FORJ_APP", tc.app)
			makertest.WriteFile(t, "go.mod", "module example.com/app\n")
			makertest.WriteFile(t, "migrations/migrations.go", "package migrations\n")
			cmd := MigrationCmd{Name: "create_widgets", Connection: tc.conn, NoOpen: true}
			if err := cmd.Run(); err != nil {
				t.Fatal(err)
			}
			catalog := filepath.Join("migrations", "migration_catalog_gen.go")
			makertest.AssertContains(t, catalog, []string{strconv.Quote(tc.app + "/" + tc.conn), strconv.Quote("example.com/app/migrations/" + tc.dir)})
			files, err := filepath.Glob(filepath.Join("migrations", tc.dir, "*create_widgets.go"))
			if err != nil || len(files) != 1 {
				t.Fatalf("migration files: %v, %v", files, err)
			}
			cmd.Remove = true
			if err := cmd.Run(); err != nil {
				t.Fatal(err)
			}
			makertest.AssertMissing(t, files[0])
		})
	}
}
