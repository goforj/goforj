package generate

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"goforj.dev/internal/resourceenv"
)

// TestProjectDatabaseDriversMatchesGeneration keeps deployment inventory on the same Project snapshot and ownership rules as emitted source.
func TestProjectDatabaseDriversMatchesGeneration(t *testing.T) {
	for _, tc := range []struct {
		name, example, owner, want string
	}{
		{"manifest", "DB_DRIVER=sqlite\nDB_SUPPORTED_DRIVERS=sqlite,postgres\n", "", "postgres,sqlite"},
		{"owner precedence", "DB_DRIVER=postgres\nDB_SUPPORTED_DRIVERS=postgres\n", "DB_DRIVER=mysql\nDB_SUPPORTED_DRIVERS=mysql\n", "mysql,sqlite"},
		{"active fallback", "DB_DRIVER=postgresql\n", "", "postgres,sqlite"},
		{"named fallback", "DB_DRIVER=sqlite\nDB_REPORTS_DRIVER=mariadb\n", "", "mysql,sqlite"},
		{"App fallback", "DB_DRIVER=sqlite\nDB_CHILD_DB_DRIVER=postgres\n", "", "postgres,sqlite"},
		{"empty active", "DB_DRIVER=\nDB_SUPPORTED_DRIVERS=postgres\n", "", "postgres,sqlite"},
		{"local driver", "DB_DRIVER=mysql\nDB_SUPPORTED_DRIVERS=mysql\n", "", "mysql,sqlite"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			config := "project_name: Shop\nmodule_name: example.com/shop\nrender:\n  components: [cli, database_sqlite]\napps:\n  db-child:\n    components: [cli, database_sqlite]\n"
			for name, text := range map[string]string{".goforj.yml": config, ".env.example": tc.example, ".env": tc.owner} {
				if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0600); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("DB_SUPPORTED_DRIVERS", "mysql,postgres")
			layers, err := resourceenv.ReadDotenvLayers(root)
			if err != nil {
				t.Fatal(err)
			}
			selection, err := ProjectDatabaseSelection(root, layers)
			drivers := selection.Supported
			if err != nil || !slices.Equal(drivers, strings.Split(tc.want, ",")) {
				t.Fatalf("inventory = %v, %v; want %s", drivers, err, tc.want)
			}
			active := map[string]string{"owner precedence": "mysql", "active fallback": "postgres", "local driver": "mysql"}[tc.name]
			if active == "" {
				active = "sqlite"
			}
			if selection.Active != active {
				t.Fatalf("active driver = %s, want %s", selection.Active, active)
			}
			output := filepath.Join(root, DatabaseConnectionsPath)
			if _, err := os.Stat(output); !os.IsNotExist(err) {
				t.Fatal("inventory wrote generated source")
			}
			if err := os.MkdirAll(filepath.Dir(output), 0755); err != nil {
				t.Fatal(err)
			}
			if err := RestoreDatabaseAccessors(root); err != nil {
				t.Fatal(err)
			}
			source, err := os.ReadFile(output)
			if err != nil {
				t.Fatal(err)
			}
			manifest := "var compiledDatabaseDrivers = []string{\n"
			for _, driver := range drivers {
				manifest += "\t\"" + driver + "\",\n"
			}
			if !strings.Contains(string(source), manifest+"}") {
				t.Fatal("inventory differs from generated compiled manifest")
			}
		})
	}
}

// TestProjectDatabaseDriversErrors preserves generator failures instead of claiming support for an invalid build contract.
func TestProjectDatabaseDriversErrors(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".goforj.yml"), []byte("render: [invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ProjectDatabaseSelection(root, resourceenv.DotenvLayers{}); err == nil {
		t.Fatal("accepted an invalid Project")
	}
	for _, source := range []string{"DB_DRIVER=sqlite\nDB_SUPPORTED_DRIVERS=unknown\n", "DB_DRIVER=postgres\nDB_SUPPORTED_DRIVERS=mysql\n", "malformed='\n"} {
		if err := os.WriteFile(filepath.Join(root, ".goforj.yml"), []byte("project_name: Shop\nrender:\n  components: [cli, database_sqlite]\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, ".env"), []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
		layers, err := resourceenv.ReadDotenvLayers(root)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ProjectDatabaseSelection(root, layers); err == nil {
			t.Fatal("accepted invalid Project driver input")
		}
	}
}
