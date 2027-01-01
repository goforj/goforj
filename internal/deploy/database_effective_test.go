package deploy

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"goforj.dev/internal/compose"
	"goforj.dev/internal/generate"
	"gopkg.in/yaml.v3"
)

// TestEffectiveDatabaseDSN resolves App-owned and named defaults before creating
// services, with identical private references for preview and release preparation.
func TestEffectiveDatabaseDSN(t *testing.T) {
	for _, tc := range []struct{ name, production, app, driver, key, connection string }{
		{"root", "DB_DRIVER=postgres\nDB_DSN=postgres://private-user:private-secret@external.invalid/app\n", "app", "postgres", "DB_DSN", "default"},
		{"named App", "DB_DB_DRIVER=mysql\nDB_DB_DSN=private-user:private-secret@tcp(external.invalid)/app\n", "db", "mysql", "DB_DB_DSN", "default"},
		{"named default", "DB_DEFAULT=reports\nDB_REPORTS_DRIVER=postgres\nDB_REPORTS_DSN=postgres://private-user:private-secret@external.invalid/reports\n", "app", "postgres", "DB_REPORTS_DSN", "reports"},
		{"App named default", "DB_DB_DEFAULT=reports\nDB_REPORTS_DRIVER=postgres\nDB_REPORTS_DSN=postgres://private-user:private-secret@external.invalid/reports\n", "db", "postgres", "DB_REPORTS_DSN", "reports"},
		{"App named override", "DB_DB_DEFAULT=reports\nDB_REPORTS_DRIVER=postgres\nDB_REPORTS_DSN=ignored\nDB_DB_REPORTS_DRIVER=mysql\nDB_DB_REPORTS_DSN=private-user:private-secret@tcp(external.invalid)/reports\n", "db", "mysql", "DB_DB_REPORTS_DSN", "reports"},
		{"empty App named DSN fallback", "DB_DB_DEFAULT=reports\nDB_REPORTS_DRIVER=postgres\nDB_REPORTS_DSN=ignored\nDB_DB_DRIVER=postgres\nDB_DB_DSN=postgres://private-user:private-secret@external.invalid/reports\nDB_DB_REPORTS_DSN=\n", "db", "postgres", "DB_DB_DSN", "reports"},
		{"empty named DSN fallback", "DB_DEFAULT=reports\nDB_DRIVER=postgres\nDB_DSN=postgres://private-user:private-secret@external.invalid/reports\nDB_REPORTS_DSN=\n", "app", "postgres", "DB_DSN", "reports"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := writeDatabaseSelectionFixture(t, "sqlite", "sqlite,mysql,postgres", tc.production)
			for _, preview := range []bool{true, false} {
				var plan *deploymentPlan
				var err error
				if preview {
					plan, err = (Cmd{Target: "production", EnvFile: file}).previewPlan(t.Context())
				} else {
					plan, err = planTargetInputs(".", "production", &releaseWork{dir: "release"}, file)
				}
				if err != nil {
					t.Fatal(err)
				}
				summary := plan.previewApp(tc.app)
				if summary.Database != tc.driver || summary.DatabaseOwner != "external" || plan.Services["database_"+tc.app] != nil {
					t.Fatalf("wrong ownership: %+v", summary)
				}
				for _, service := range []string{tc.app, "migrate_" + tc.app} {
					env := plan.Services[service]["environment"].(map[string]string)
					if env["DB_DRIVER"] != tc.driver || env["DB_DSN"] != compose.FileValue(tc.key) || env["DB_DEFAULT"] != tc.connection {
						t.Fatalf("%s did not pin its effective connection", service)
					}
					if tc.connection != "default" && env["DB_REPORTS_DSN"] != compose.FileValue(tc.key) {
						t.Fatalf("%s retained a competing named DSN", service)
					}
				}
				body, err := yaml.Marshal(plan.deploymentStack)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(body), "private-secret") || strings.Contains(string(body), "external.invalid") {
					t.Fatal("manifest exposed a database setting")
				}
			}
		})
	}
}

// TestEffectiveDatabaseDSNConflicts rejects competing endpoint descriptions and
// absent compiled drivers without disclosing connection values or writing state.
func TestEffectiveDatabaseDSNConflicts(t *testing.T) {
	for _, tc := range []struct{ name, settings, supported, want string }{
		{"root endpoint", "DB_DRIVER=postgres\nDB_DSN=private-secret\nDB_HOST=private-host\n", "sqlite,postgres", "conflicting DB_DSN and DB_HOST"},
		{"App endpoint", "DB_DB_DRIVER=postgres\nDB_DB_DSN=private-secret\nDB_DB_HOST=private-host\n", "sqlite,postgres", "conflicting DB_DB_DSN and DB_DB_HOST"},
		{"named endpoint", "DB_DEFAULT=reports\nDB_REPORTS_DRIVER=postgres\nDB_REPORTS_DSN=private-secret\nDB_REPORTS_HOST=private-host\n", "sqlite,postgres", "conflicting DB_REPORTS_DSN and DB_REPORTS_HOST"},
		{"secondary named endpoint", "DB_REPORTS_DSN=private-secret\nDB_REPORTS_HOST=private-host\n", "sqlite", "conflicting DB_REPORTS_DSN and DB_REPORTS_HOST"},
		{"App secondary named endpoint", "DB_DB_REPORTS_DSN=private-secret\nDB_DB_REPORTS_HOST=private-host\n", "sqlite", "conflicting DB_DB_REPORTS_DSN and DB_DB_REPORTS_HOST"},
		{"named driver", "DB_REPORTS_DRIVER=postgres\nDB_REPORTS_DSN=private-secret\n", "sqlite", "not compiled"},
		{"App named driver", "DB_DB_REPORTS_DRIVER=postgres\nDB_DB_REPORTS_DSN=private-secret\n", "sqlite", "not compiled"},
		{"unknown named driver", "DB_REPORTS_DRIVER=oracle\n", "sqlite", "set DB_REPORTS_DRIVER"},
		{"whitespace DSN", "DB_DSN='   '\n", "sqlite", "set DB_DSN"},
		{"whitespace driver", "DB_DRIVER='   '\n", "sqlite", "set DB_DRIVER"},
		{"invalid default", "DB_DEFAULT=reports:archive\n", "sqlite", "set DB_DEFAULT"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := writeDatabaseSelectionFixture(t, "sqlite", tc.supported, tc.settings)
			_, err := (Cmd{Target: "production", EnvFile: file}).previewPlan(t.Context())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("wanted %s, got %v", tc.want, err)
			}
			if strings.Contains(err.Error(), "private-secret") || strings.Contains(err.Error(), "private-host") {
				t.Fatal("error exposed connection material")
			}
			if _, err := os.Stat(deploymentDir); !os.IsNotExist(err) {
				t.Fatal("validation wrote deployment state")
			}
		})
	}
}

// TestEffectiveDatabaseIsolation pins named Apps to their own roots even when a
// default App selects a named DSN through a production-wide DB_DEFAULT.
func TestEffectiveDatabaseIsolation(t *testing.T) {
	file := writeDatabaseSelectionFixture(t, "postgres", "sqlite,postgres", "DB_DEFAULT=reports\nDB_REPORTS_DRIVER=postgres\nDB_REPORTS_DSN=private-secret\nDB_DSN=ignored-root\n")
	plan, err := (Cmd{Target: "production", EnvFile: file}).previewPlan(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, app := range []string{"db", "db-child"} {
		if plan.previewApp(app).DatabaseOwner != "compose" {
			t.Fatalf("%s adopted default App DSN", app)
		}
		for _, service := range []string{app, "migrate_" + app} {
			env := plan.Services[service]["environment"].(map[string]string)
			if env["DB_DEFAULT"] != "default" || env["DB_DSN"] != "" {
				t.Fatalf("%s can inherit another App connection", service)
			}
		}
	}
}

// TestEffectiveSQLiteConnection allows explicit durable DSNs and driver-specific
// paths while preserving the established managed DB_DATABASE default.
func TestEffectiveSQLiteConnection(t *testing.T) {
	for _, tc := range []struct {
		key, value string
		valid      bool
	}{
		{"DB_DSN", "/data/custom.db", true}, {"DB_DSN", "file:/data/custom.db?_pragma=foreign_keys(1)", true},
		{"DB_SQLITE_DATABASE", "/data/alternate.db", true}, {"DB_DATABASE", "legacy-local.db", true},
		{"DB_DSN", ":memory:", false}, {"DB_DSN", "file:/data/custom.db?mode=memory", false},
		{"DB_DSN", "relative.db", false}, {"DB_DSN", "/data/../outside.db", false},
		{"DB_DSN", "file://remote/data/custom.db", false}, {"DB_DSN", "file:%zz", false},
		{"DB_SQLITE_DATABASE", "/outside.db", false},
	} {
		t.Run(tc.key+"/"+tc.value, func(t *testing.T) {
			file := writeDatabaseSelectionFixture(t, "sqlite", "sqlite", tc.key+"="+tc.value+"\n")
			plan, err := (Cmd{Target: "production", EnvFile: file}).previewPlan(t.Context())
			if !tc.valid {
				if err == nil || !strings.Contains(err.Error(), tc.key) {
					t.Fatalf("invalid SQLite connection: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, service := range []string{"app", "migrate_app"} {
				env := plan.Services[service]["environment"].(map[string]string)
				if env["DB_DATABASE"] != "/data/_data/sqlite/app.db" {
					t.Fatal("changed managed SQLite path")
				}
				if tc.key != "DB_DATABASE" && env[tc.key] != compose.FileValue(tc.key) {
					t.Fatal("lost explicit SQLite connection")
				}
			}
		})
	}
}

// TestDatabaseGeneratedInventoryCleanCheckout exercises the generator, descriptor,
// preview, release planner and real Compose expansion with only committed inputs.
func TestDatabaseGeneratedInventoryCleanCheckout(t *testing.T) {
	file := writeDatabaseSelectionFixture(t, "sqlite", "sqlite,postgres", "DB_DEFAULT=reports\nDB_REPORTS_DRIVER=postgres\nDB_REPORTS_DSN=postgres://private-user:private-secret@external.invalid/reports\nDB_DB_DEFAULT=reports\n")
	local := "DB_DRIVER=sqlite\nDB_SUPPORTED_DRIVERS=sqlite,postgres\nDB_REPORTS_DRIVER=postgres\nDB_REPORTS_DSN=postgres://local.invalid/reports\nDB_DB_REPORTS_DRIVER=postgres\nDB_DB_REPORTS_DSN=postgres://local.invalid/reports\n"
	if err := os.Remove(".env"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(".env.example", []byte(local), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(generate.DatabaseConnectionsPath), 0755); err != nil {
		t.Fatal(err)
	}
	if err := generate.RestoreDatabaseAccessors("."); err != nil {
		t.Fatal(err)
	}
	source, err := os.ReadFile(generate.DatabaseConnectionsPath)
	if err != nil || !strings.Contains(string(source), `"postgres"`) || !strings.Contains(string(source), `"sqlite"`) {
		t.Fatal("generation lost the compiled driver inventory")
	}
	plan, err := planTargetInputs(".", "production", &releaseWork{dir: "release"}, file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (Cmd{Target: "production", EnvFile: file}).previewPlan(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("docker", "compose", "version").Run(); err != nil {
		t.Skip("planner and generator passed; Docker Compose unavailable")
	}
	for _, app := range plan.apps {
		for _, service := range []string{app, "migrate_" + app} {
			plan.Services[service]["image"] = "fixture:latest"
			plan.Services[service]["env_file"] = []string{file}
		}
	}
	body, err := yaml.Marshal(plan.deploymentStack)
	if err != nil {
		t.Fatal(err)
	}
	inputs, err := compose.ReleaseInputs(append([]byte(deploymentHeader), body...), file, false)
	if err != nil {
		t.Fatal(err)
	}
	manifest := deploymentHeader + string(body)
	if inputs.Manifest != "" {
		manifest = inputs.Manifest
	}
	cmd := exec.Command("docker", "compose", "--project-directory", ".", "--env-file", file, "-f", "-", "config", "--format", "json")
	cmd.Env = inputs.Env
	cmd.Stdin = strings.NewReader(manifest)
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("Compose expansion failed: %v", err)
	}
	var doc struct {
		Services map[string]struct{ Environment map[string]string }
	}
	if err := json.Unmarshal(output, &doc); err != nil {
		t.Fatal(err)
	}
	for _, app := range []string{"app", "db"} {
		for _, service := range []string{app, "migrate_" + app} {
			env := doc.Services[service].Environment
			if env["DB_DRIVER"] != "postgres" || env["DB_DSN"] != "postgres://private-user:private-secret@external.invalid/reports" || env["DB_REPORTS_DSN"] != env["DB_DSN"] {
				t.Fatalf("%s resolved another database", service)
			}
		}
	}
}

// TestExternalDatabaseDSNWithoutDocker accepts complete DSNs without requiring
// host fields when the Project has no managed database infrastructure.
func TestExternalDatabaseDSNWithoutDocker(t *testing.T) {
	file := writeDatabaseSelectionFixture(t, "postgres", "sqlite,postgres", "DB_DRIVER=postgres\nDB_DSN=private-dsn\nDB_DB_DRIVER=postgres\nDB_DB_DSN=private-app-dsn\nDB_CHILD_DB_DRIVER=postgres\nDB_CHILD_DB_DSN=private-child-dsn\n")
	config, err := os.ReadFile(".goforj.yml")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(".goforj.yml", []byte(strings.ReplaceAll(string(config), "docker, ", "")), 0600); err != nil {
		t.Fatal(err)
	}
	plan, err := (Cmd{Target: "production", EnvFile: file}).previewPlan(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, app := range plan.apps {
		if summary := plan.previewApp(app); summary.Database != "postgres" || summary.DatabaseOwner != "external" {
			t.Fatalf("incorrect DSN ownership for %s", app)
		}
	}
	if len(plan.passwordKeys) != 0 {
		t.Fatal("external DSNs requested managed database credentials")
	}
}
