package generate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestGenerateDBFilesUsesDatabasePackageAndSelectedDrivers preserves the generated database API for selected drivers.
func TestGenerateDBFilesUsesDatabasePackageAndSelectedDrivers(t *testing.T) {
	t.Setenv("DB_DRIVER", "postgres")
	t.Setenv("DB_ANALYTICS_DRIVER", "sqlite")

	root, err := os.MkdirTemp("", ".tmp-db-generate-*")
	if err != nil {
		t.Fatalf("mkdir temp module root: %v", err)
	}
	defer os.RemoveAll(root)
	if err := os.MkdirAll(filepath.Join(root, "internal", "resources", "database"), 0o755); err != nil {
		t.Fatalf("mkdir database package: %v", err)
	}

	written, err := GenerateDBFiles(root)
	if err != nil {
		t.Fatalf("GenerateDBFiles returned error: %v", err)
	}
	if written == 0 {
		t.Fatal("expected generated db files to be written")
	}

	genPath := filepath.Join(root, "internal", "resources", "database", "connections_gen.go")
	src, err := os.ReadFile(genPath)
	if err != nil {
		t.Fatalf("read connections_gen.go: %v", err)
	}
	content := string(src)
	for _, expected := range []string{
		"package database",
		`"goforj.dev/orm/plugins/pgx"`,
		`"goforj.dev/sqlite"`,
		`sql.Open("pgx", dsn)`,
		`sql.Open(sqlite.DriverName, dsn)`,
		`func (c *Connections) GetAnalytics()`,
		`func (c *Connections) ReadinessChecks() []ReadinessCheck`,
		`Name: "db_analytics"`,
	} {
		if !strings.Contains(content, expected) {
			t.Fatalf("expected generated db source to contain %q", expected)
		}
	}
	if strings.Contains(content, `"github.com/go-sql-driver/mysql"`) {
		t.Fatal("did not expect generated db source to import mysql driver")
	}
}

// TestGenerateDBAccessorsFollowInstalledScaffold covers standalone generation before and after render.
func TestGenerateDBAccessorsFollowInstalledScaffold(t *testing.T) {
	t.Setenv("DB_ANALYTICS_DRIVER", "sqlite")
	root := t.TempDir()
	output := filepath.Join(root, DatabaseConnectionsPath)
	dir := filepath.Dir(output)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		source string
		scoped bool
	}{
		{"package database\n// type ScopedConnections is absent from this release.\ntype Connections struct{}\n", false},
		{"package database\ntype ScopedConnections struct{}\n", true},
	} {
		if err := os.WriteFile(filepath.Join(dir, "connections.go"), []byte(tc.source), 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := GenerateDBFiles(root); err != nil {
			t.Fatal(err)
		}
		src, err := os.ReadFile(output)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(src), "func (c *Connections) GetAnalytics()") ||
			strings.Contains(string(src), "func (s ScopedConnections) GetAnalytics()") != false {
			t.Fatalf("wrong accessors for scaffold %q", tc.source)
		}
		if changed, err := GenerateDBFiles(root); changed != 0 || err != nil {
			t.Fatalf("second generation changed %d files: %v", changed, err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "connections.go"), []byte("package"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := GenerateDBFiles(root); err == nil {
		t.Fatal("accepted invalid database scaffold")
	}
}

func TestGenerateDBFilesUsesSupportedDrivers(t *testing.T) {
	t.Setenv("DB_DRIVER", "mysql")
	t.Setenv("DB_SUPPORTED_DRIVERS", "mysql")

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "internal", "resources", "database"), 0o755); err != nil {
		t.Fatalf("mkdir database package: %v", err)
	}

	if _, err := GenerateDBFiles(root); err != nil {
		t.Fatalf("GenerateDBFiles returned error: %v", err)
	}

	src, err := os.ReadFile(filepath.Join(root, "internal", "resources", "database", "connections_gen.go"))
	if err != nil {
		t.Fatalf("read connections_gen.go: %v", err)
	}
	content := string(src)
	if !strings.Contains(content, `"goforj.dev/sqlite"`) {
		t.Fatal("expected generated db source to keep sqlite as the no-env fallback")
	}
	if !strings.Contains(content, `"github.com/go-sql-driver/mysql"`) {
		t.Fatal("expected generated db source to include mysql from DB_SUPPORTED_DRIVERS")
	}
}

func TestGenerateDBFilesIgnoresDriverHelperDatabaseKeys(t *testing.T) {
	t.Setenv("DB_DRIVER", "mysql")
	t.Setenv("DB_DATABASE", "db")
	t.Setenv("DB_SQLITE_DATABASE", "./_data/sqlite/app.db")

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "internal", "resources", "database"), 0o755); err != nil {
		t.Fatalf("mkdir database package: %v", err)
	}

	if _, err := GenerateDBFiles(root); err != nil {
		t.Fatalf("GenerateDBFiles returned error: %v", err)
	}

	src, err := os.ReadFile(filepath.Join(root, "internal", "resources", "database", "connections_gen.go"))
	if err != nil {
		t.Fatalf("read connections_gen.go: %v", err)
	}
	content := string(src)
	for _, unwanted := range []string{
		`func (c *Connections) GetSqlite()`,
		`Name: "db_sqlite"`,
		`readinessCheck(ctx, "sqlite")`,
	} {
		if strings.Contains(content, unwanted) {
			t.Fatalf("generated db source should not contain helper connection %q:\n%s", unwanted, content)
		}
	}
}

// TestDatabasePGXPluginSelection pins the nested plugin only when the generated driver manifest includes PostgreSQL.
func TestDatabasePGXPluginSelection(t *testing.T) {
	const plugin = "goforj.dev/orm/plugins/pgx"
	for _, tc := range []struct {
		name   string
		values map[string]string
		pgx    bool
	}{
		{"default postgres", map[string]string{"DB_DRIVER": "postgres"}, true},
		{"postgresql alias", map[string]string{"DB_DRIVER": "postgresql"}, true},
		{"supported postgres", map[string]string{"DB_SUPPORTED_DRIVERS": "sqlite,postgres"}, true},
		{"supported alias", map[string]string{"DB_SUPPORTED_DRIVERS": "sqlite,postgresql"}, true},
		{"named postgres", map[string]string{"DB_ANALYTICS_DRIVER": "postgres"}, true},
		{"deduplicated aliases", map[string]string{"DB_DRIVER": "postgres", "DB_ANALYTICS_DRIVER": "postgresql"}, true},
		{"default sqlite", nil, false},
		{"mysql", map[string]string{"DB_DRIVER": "mysql", "DB_SUPPORTED_DRIVERS": "mysql"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeModuleRequirementsFixture(t, root, map[string]string{"go.mod": "module example.com/database\n\ngo 1.27.0\n"})
			input := fixtureGenerationInput(root, tc.values)
			if _, err := generateDBFiles(input); err != nil {
				t.Fatal(err)
			}
			source, err := os.ReadFile(filepath.Join(root, DatabaseConnectionsPath))
			if err != nil {
				t.Fatal(err)
			}
			content := string(source)
			wantImports := 0
			if tc.pgx {
				wantImports = 1
				for _, want := range []string{`_ "` + plugin + `"`, `case "postgres", "postgresql":`, `sql.Open("pgx", dsn)`, `return pool, "postgres", err`} {
					if !strings.Contains(content, want) {
						t.Errorf("generated source missing %q", want)
					}
				}
			}
			if strings.Count(content, `"`+plugin+`"`) != wantImports || strings.Contains(content, `"github.com/jackc/pgx/v5/stdlib"`) {
				t.Fatalf("unexpected PostgreSQL imports:\n%s", content)
			}
			if _, err := syncGeneratedModuleRequirements(root, GenerationSelection{Database: true}); err != nil {
				t.Fatal(err)
			}
			versions := moduleRequirementsFixtureVersions(readModuleRequirementsFixture(t, root))
			wantVersion := ""
			if tc.pgx {
				wantVersion = "v0.1.0"
			}
			if versions[plugin] != wantVersion {
				t.Fatalf("plugin version=%q want=%q; requirements=%v", versions[plugin], wantVersion, versions)
			}
			if changed, err := generateDBFiles(input); err != nil || changed != 0 {
				t.Fatalf("second generation changed=%d error=%v", changed, err)
			}
			if changed, err := syncGeneratedModuleRequirements(root, GenerationSelection{Database: true}); err != nil || changed {
				t.Fatalf("second pin sync changed=%v error=%v", changed, err)
			}
		})
	}
}

// TestPostgresDriverReplacements protects an active fork against the adapter's transitive version requirements.
func TestPostgresDriverReplacements(t *testing.T) {
	const base = "module example.com/fork\n\ngo 1.27.0\n\nrequire goforj.dev/orm v0.10.3\nrequire github.com/jackc/pgx/v5 v5.14.1\n"
	for _, tc := range []struct {
		name, replace string
		adapter       bool
	}{
		{"all ORM versions", "goforj.dev/orm => ../orm", false},
		{"selected ORM version", "goforj.dev/orm v0.10.3 => ../orm", false},
		{"selected pgx version", "github.com/jackc/pgx/v5 v5.14.1 => ../pgx", false},
		{"unselected ORM version", "goforj.dev/orm v0.9.0 => ../orm", true},
		{"unrelated fork", "example.org/other => ../other", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeModuleRequirementsFixture(t, root, map[string]string{"go.mod": base + "replace " + tc.replace + "\n"})
			input := fixtureGenerationInput(root, map[string]string{"DB_DRIVER": "postgres"})
			if _, err := generateDBFiles(input); err != nil {
				t.Fatal(err)
			}
			source, err := os.ReadFile(filepath.Join(root, DatabaseConnectionsPath))
			if err != nil {
				t.Fatal(err)
			}
			const adapter = "goforj.dev/orm/plugins/pgx"
			if strings.Contains(string(source), adapter) != tc.adapter || strings.Contains(string(source), "github.com/jackc/pgx/v5/stdlib") == tc.adapter {
				t.Fatalf("unexpected PostgreSQL registration:\n%s", source)
			}
			if _, err := syncGeneratedModuleRequirements(root, GenerationSelection{Database: true}); err != nil {
				t.Fatal(err)
			}
			versions := moduleRequirementsFixtureVersions(readModuleRequirementsFixture(t, root))
			if (versions[adapter] != "") != tc.adapter {
				t.Fatalf("adapter requirement does not match registration: %v", versions)
			}
			if strings.HasPrefix(tc.replace, "goforj.dev/orm ") && !tc.adapter && versions["goforj.dev/orm"] != "v0.10.3" {
				t.Fatalf("fork displaced: %v", versions)
			}
		})
	}
}

// TestPostgresDriverInvalidManifest keeps the previous registration intact when replacements cannot be read.
func TestPostgresDriverInvalidManifest(t *testing.T) {
	root := t.TempDir()
	const original = "package database\n"
	writeModuleRequirementsFixture(t, root, map[string]string{"go.mod": "invalid directive\n", DatabaseConnectionsPath: original})
	input := fixtureGenerationInput(root, map[string]string{"DB_DRIVER": "postgres"})
	if _, err := generateDBFiles(input); err == nil || !strings.Contains(err.Error(), "parse generated module requirements") {
		t.Fatalf("invalid manifest error = %v", err)
	}
	if source, err := os.ReadFile(filepath.Join(root, DatabaseConnectionsPath)); err != nil || string(source) != original {
		t.Fatalf("registration changed: %q, %v", source, err)
	}
}

// TestPostgresAdapterForkTransition prevents tidy from selecting an unmodified upstream module before pruning the old adapter.
func TestPostgresAdapterForkTransition(t *testing.T) {
	for _, path := range []string{"goforj.dev/orm", "github.com/jackc/pgx/v5"} {
		t.Run(path, func(t *testing.T) {
			version := "v0.10.3"
			if path == "github.com/jackc/pgx/v5" {
				version = "v5.7.0"
			}
			root := t.TempDir()
			const plugin = "goforj.dev/orm/plugins/pgx"
			const original = "package database\nimport _ \"" + plugin + "\"\n"
			const base = "module example.com/fork\n\ngo 1.27.0\n\n"
			require := "require " + path + " " + version + "\nreplace " + path + " " + version + " => ../fork\n"
			manifest := base + require + "require " + plugin + " v0.1.0\n"
			writeModuleRequirementsFixture(t, root, map[string]string{"go.mod": manifest, DatabaseConnectionsPath: original})
			for _, driver := range []string{"postgres", "sqlite"} {
				input := fixtureGenerationInput(root, map[string]string{"DB_DRIVER": driver, "DB_SUPPORTED_DRIVERS": driver})
				if _, err := generateDBFiles(input); err == nil || !strings.Contains(err.Error(), path+" "+version) || !strings.Contains(err.Error(), "-droprequire="+plugin) {
					t.Fatalf("%s: expected explanation of fork conflict, got %v", driver, err)
				}
			}
			if changed, err := syncGeneratedModuleRequirements(root, GenerationSelection{Cache: true}); err == nil || changed || !strings.Contains(err.Error(), "-droprequire="+plugin) {
				t.Fatalf("sync without database generation: changed=%v, %v", changed, err)
			}
			for file, before := range map[string]string{"go.mod": manifest, DatabaseConnectionsPath: original} {
				if after, err := os.ReadFile(filepath.Join(root, file)); err != nil || string(after) != before {
					t.Fatalf("%s changed before resolving fork conflict: %q, %v", file, after, err)
				}
			}
			writeModuleRequirementsFixture(t, root, map[string]string{"go.mod": base + require})
			input := fixtureGenerationInput(root, map[string]string{"DB_DRIVER": "sqlite"})
			if changed, err := generateDBFiles(input); err != nil || changed != 1 {
				t.Fatalf("regenerate after removing adapter: changed=%d, %v", changed, err)
			}
		})
	}
}
