package makecmd

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/goforj/goforj/makecmd/internal/makertest"
)

func TestMigrationCmdRemoveDeletesMatchingMigrationFiles(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	makertest.WriteFile(t, "go.mod", "module example.com/app\n")

	path := filepath.Join("migrations", "2026_01_01_000001_create_widgets.go")
	other := filepath.Join("migrations", "2026_01_01_000002_create_accounts.go")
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

func TestMigrationCmdExpandedLayoutUsesAppDefault(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	makertest.WriteFile(t, "go.mod", "module example.com/app\n")
	t.Setenv("DB_DRIVER", "sqlite")
	makertest.WriteFile(t, filepath.Join("migrations", "app", "default", ".keep"), "")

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
