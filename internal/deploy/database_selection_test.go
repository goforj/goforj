package deploy

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"goforj.dev/internal/compose"
	"goforj.dev/internal/generate"
	"goforj.dev/project"
	"gopkg.in/yaml.v3"
)

// writeDatabaseSelectionFixture keeps local generation inputs separate from production settings and host infrastructure.
func writeDatabaseSelectionFixture(t *testing.T, local, supported, production string) string {
	t.Helper()
	t.Chdir(t.TempDir())
	config := "project_name: Shop\nmodule_name: example.com/shop\nrender:\n  components: [cli, web_api, docker, database_" + local + "]\napps:\n  db:\n    components: [cli, web_api, docker, database_" + local + "]\n  db-child:\n    components: [cli, web_api, docker, database_" + local + "]\n"
	for name, text := range map[string]string{
		".goforj.yml":    config,
		".env":           "DB_DRIVER=" + local + "\nDB_SUPPORTED_DRIVERS=" + supported + "\nCOMPOSE_PROFILES=mysql,postgres\n",
		"production.env": production,
	} {
		if err := os.WriteFile(name, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return "production.env"
}

// productionDatabaseFixture gives each App separate settings, including Apps whose names start with DB.
func productionDatabaseFixture(driver string) string {
	values := "DB_DRIVER=" + driver + "\nDB_HOST=production.invalid\nDB_PORT=5432\nDB_USERNAME=fixture\nDB_PASSWORD=fixture-secret\nDB_DATABASE=fixture\n"
	return values + strings.ReplaceAll(values, "DB_", "DB_DB_") + strings.ReplaceAll(values, "DB_", "DB_CHILD_DB_")
}

// TestProductionDatabaseDriverSelection verifies previews and production plans share every supported cross-driver choice.
func TestProductionDatabaseDriverSelection(t *testing.T) {
	for _, local := range []string{"sqlite", "mysql", "postgres"} {
		for _, target := range []string{"sqlite3", "mariadb", "postgresql"} {
			t.Run(local+"/"+target, func(t *testing.T) {
				path := writeDatabaseSelectionFixture(t, local, "sqlite,mysql,postgres", productionDatabaseFixture(target))
				t.Setenv("DB_DRIVER", "invalid-shell")
				t.Setenv("DB_HOST", "developer.invalid")
				preview, err := (Cmd{Target: "production", EnvFile: path}).previewPlan(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				plan, err := planTargetInputs(".", "production", &releaseWork{dir: "release"}, path)
				if err != nil {
					t.Fatal(err)
				}
				want := project.CanonicalResourceDriver(project.ResourceDatabase, target)
				owner := "external"
				if want == "sqlite" {
					owner = "volume"
				}
				for _, p := range []*deploymentPlan{preview, plan} {
					for name, key := range map[string]string{"app": "DB_DATABASE", "db": "DB_DB_DATABASE", "db-child": "DB_CHILD_DB_DATABASE"} {
						app := p.previewApp(name)
						if app.Database != want || app.DatabaseOwner != owner {
							t.Fatalf("%s preview database = %s/%s", name, app.Database, app.DatabaseOwner)
						}
						for _, service := range []string{name, "migrate_" + name} {
							env := p.Services[service]["environment"].(map[string]string)
							if env["DB_DRIVER"] != want || (want != "sqlite" && env["DB_DATABASE"] != compose.FileValue(key)) {
								t.Fatalf("%s retained the local database: %v", service, env)
							}
							if prefix := project.AppEnvironmentPrefix(name); prefix != "" && env[prefix+"_DB_DRIVER"] != want {
								t.Fatalf("%s retained an App driver overlay", service)
							}
						}
						if p.Services["database_"+name] != nil {
							t.Fatal("explicit external or SQLite selection created a database service")
						}
					}
				}
			})
		}
	}
}

// TestProductionDatabaseDriverErrors prevents missing, invalid or uncompiled settings from adopting a local fallback.
func TestProductionDatabaseDriverErrors(t *testing.T) {
	for _, tc := range []struct{ name, settings, want string }{
		{"empty", "DB_DRIVER=\n", "set DB_DRIVER"},
		{"unknown", "DB_DRIVER=oracle\n", "set DB_DRIVER"},
		{"not compiled", "DB_DRIVER=postgres\nDB_SUPPORTED_DRIVERS=sqlite,postgres\n", "not compiled"},
		{"empty App override", "DB_DRIVER=sqlite\nDB_DB_DRIVER=\n", "set DB_DB_DRIVER"},
		{"missing host", "DB_DRIVER=mysql\nDB_HOST=\n", "DB_HOST"},
		{"missing credentials", "DB_DRIVER=mysql\nDB_HOST=production.invalid\n", "DB_PORT"},
		{"invalid port", "DB_DRIVER=mysql\nDB_HOST=production.invalid\nDB_PORT=65536\n", "between 1 and 65535"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeDatabaseSelectionFixture(t, "sqlite", "sqlite,mysql", tc.settings)
			if _, err := (Cmd{Target: "production", EnvFile: path}).previewPlan(t.Context()); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
		})
	}
}

// TestProductionDatabaseIsolation keeps a named App's migrations off the default App's external database.
func TestProductionDatabaseIsolation(t *testing.T) {
	const external = "DB_HOST=production.invalid\nDB_PORT=5432\nDB_USERNAME=app\nDB_PASSWORD=fixture\nDB_DATABASE=shop\n"
	path := writeDatabaseSelectionFixture(t, "mysql", "sqlite,mysql,postgres", external)
	for _, driver := range []string{"", "DB_DRIVER=postgres\n"} {
		if err := os.WriteFile(path, []byte(driver+external), 0600); err != nil {
			t.Fatal(err)
		}
		plan, err := (Cmd{Target: "production", EnvFile: path}).previewPlan(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, service := range []string{"db", "migrate_db", "db-child", "migrate_db-child"} {
			env := plan.Services[service]["environment"].(map[string]string)
			if env["DB_DRIVER"] != "mysql" || env["DB_HOST"] != "database_"+strings.TrimPrefix(service, "migrate_") || env["DB_PORT"] != "3306" {
				t.Fatalf("%s lost its managed MySQL database", service)
			}
		}
	}
	if err := os.WriteFile(path, []byte(external+"DB_DB_HOST=other.invalid\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := (Cmd{Target: "production", EnvFile: path}).previewPlan(t.Context()); err == nil || !strings.Contains(err.Error(), "DB_DB_PORT") {
		t.Fatalf("incomplete App connection borrowed default credentials: %v", err)
	}
}

// TestProductionDatabaseDriverAppOverrides protects per-App ownership and managed defaults.
func TestProductionDatabaseDriverAppOverrides(t *testing.T) {
	path := writeDatabaseSelectionFixture(t, "sqlite", "sqlite,mysql,postgres", "DB_DRIVER=postgres\nDB_DB_DRIVER=mysql\nDB_CHILD_DB_DRIVER=sqlite\n")
	plan, err := (Cmd{Target: "production", EnvFile: path}).previewPlan(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for name, driver := range map[string]string{"app": "postgres", "db": "mysql", "db-child": "sqlite"} {
		app := plan.previewApp(name)
		if app.Database != driver || (driver != "sqlite" && app.DatabaseOwner != "compose") {
			t.Fatalf("%s chose %s/%s", name, app.Database, app.DatabaseOwner)
		}
	}
	if err := os.WriteFile(path, []byte("APP_ENV=production\n"), 0600); err != nil {
		t.Fatal(err)
	}
	plan, err = (Cmd{Target: "production", EnvFile: path}).previewPlan(t.Context())
	if err != nil || plan.previewApp("app").Database != "sqlite" {
		t.Fatalf("changed the default without an override: %v", err)
	}
}

// TestProductionDatabaseDriverSavedSettings keeps repeat deployments aligned with explicit-file previews.
func TestProductionDatabaseDriverSavedSettings(t *testing.T) {
	path := writeDatabaseSelectionFixture(t, "sqlite", "sqlite,postgres", "DB_DRIVER=postgres\n")
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	settings, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deploymentDir, ".env"), settings, 0600); err != nil {
		t.Fatal(err)
	}
	plan, err := planDeployment()
	if err != nil {
		t.Fatal(err)
	}
	if app := plan.previewApp("app"); app.Database != "postgres" || app.DatabaseOwner != "compose" {
		t.Fatalf("saved production driver ignored: %+v", app)
	}
	if err := os.WriteFile(".env", []byte("DB_DRIVER=sqlite\nDB_SUPPORTED_DRIVERS=unknown\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := planDeployment(); err == nil || !strings.Contains(err.Error(), "resolve compiled database drivers") {
		t.Fatalf("invalid generation contract was ignored: %v", err)
	}
}

// TestProductionDatabaseDriverCompose checks actual Compose expansion for both App and migration after a production driver change.
func TestProductionDatabaseDriverCompose(t *testing.T) {
	if err := exec.Command("docker", "compose", "version").Run(); err != nil {
		t.Skip("Docker Compose unavailable")
	}
	settings := strings.Replace(productionDatabaseFixture("postgres"), "DB_DB_DATABASE=fixture", "DB_DB_DATABASE=admin_fixture", 1)
	path := writeDatabaseSelectionFixture(t, "sqlite", "sqlite,postgres", settings)
	t.Setenv("DB_HOST", "developer.invalid")
	t.Setenv("DB_DATABASE", "developer")
	plan, err := (Cmd{Target: "production", EnvFile: path}).previewPlan(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range plan.apps {
		plan.Services[name]["image"] = "fixture:latest"
		plan.Services["migrate_"+name]["image"] = "fixture:latest"
		plan.Services[name]["env_file"] = []string{path}
		plan.Services["migrate_"+name]["env_file"] = []string{path}
	}
	body, err := yaml.Marshal(plan.deploymentStack)
	if err != nil {
		t.Fatal(err)
	}
	manifest := deploymentHeader + string(body)
	inputs, err := compose.ResolveInputs([]byte(manifest), path, false)
	if err != nil {
		t.Fatal(err)
	}
	if inputs.Manifest != "" {
		manifest = inputs.Manifest
	}
	cmd := exec.Command("docker", "compose", "--project-directory", ".", "--env-file", path, "-f", "-", "config", "--format", "json")
	cmd.Env = inputs.Env
	cmd.Stdin = strings.NewReader(manifest)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("compose config: %v", err)
	}
	var config struct {
		Services map[string]struct{ Environment map[string]string }
	}
	if err := json.Unmarshal(out, &config); err != nil {
		t.Fatal(err)
	}
	for _, name := range plan.apps {
		for _, service := range []string{name, "migrate_" + name} {
			env := config.Services[service].Environment
			want := "fixture"
			if name == "db" {
				want = "admin_fixture"
			}
			if env["DB_DRIVER"] != "postgres" || env["DB_HOST"] != "production.invalid" || env["DB_DATABASE"] != want || env["DB_PASSWORD"] != "fixture-secret" {
				t.Fatalf("incorrect production database in %s", service)
			}
		}
	}
	if _, err := os.Stat(filepath.Join("deploy", "production")); !os.IsNotExist(err) {
		t.Fatal("preview created deployment state")
	}
}

// checkGeneratedDrivers compares the plan to real generated Go source so
// a valid preview cannot conceal a missing import in the built App.
func checkGeneratedDrivers(t *testing.T, drivers []string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(generate.DatabaseConnectionsPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := generate.RestoreDatabaseAccessors("."); err != nil {
		t.Fatal(err)
	}
	code, err := os.ReadFile(generate.DatabaseConnectionsPath)
	if err != nil {
		t.Fatal(err)
	}
	manifest := "var compiledDatabaseDrivers = []string{\n"
	for _, built := range drivers {
		manifest += "\t\"" + built + "\",\n"
	}
	if !strings.Contains(string(code), manifest+"}") {
		t.Fatalf("generated driver manifest disagrees with plan: %v", drivers)
	}
}

// TestComponentDatabaseDrivers compares both services against the Go source
// generated from the same checkout, including repositories with no dotenv files.
func TestComponentDatabaseDrivers(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres", "mysql"} {
		for _, tc := range []struct{ name, source string }{
			{"absent", ""}, {"empty", ""}, {"comment", "# example\n"},
			{"unrelated", "APP_NAME=Shop\n"}, {"manifest", "DB_SUPPORTED_DRIVERS=" + driver + "\n"},
		} {
			t.Run(driver+"/"+tc.name, func(t *testing.T) {
				writePreviewFixture(t, "cli, web_api, docker, database_"+driver)
				if tc.name != "absent" {
					if err := os.WriteFile(".env.example", []byte(tc.source), 0600); err != nil {
						t.Fatal(err)
					}
				}
				plan, err := planDeployment()
				if err != nil {
					t.Fatal(err)
				}
				checkGeneratedDrivers(t, plan.dbDrivers)
				if !slices.Contains(plan.dbDrivers, driver) {
					t.Fatalf("missing %s in plan: %v", driver, plan.dbDrivers)
				}
				for _, name := range []string{"app", "migrate_app"} {
					if got := plan.Services[name]["environment"].(map[string]string)["DB_DRIVER"]; got != driver {
						t.Fatalf("%s uses %q, expected %q", name, got, driver)
					}
				}
			})
		}
	}
}

// TestComponentDriverContract keeps a development-only choice from silently
// changing the production database or bypassing the compiled manifest.
func TestComponentDriverContract(t *testing.T) {
	for _, tc := range []struct{ name, drivers, want string }{
		{"supported", "sqlite,postgres", ""},
		{"excluded", "sqlite", "database_postgres"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writePreviewFixture(t, "cli, web_api, docker, database_postgres")
			if err := os.WriteFile(".env.example", []byte("DB_DRIVER=sqlite\nDB_SUPPORTED_DRIVERS="+tc.drivers+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			plan, err := planDeployment()
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "DB_SUPPORTED_DRIVERS") {
					t.Fatalf("missing driver instructions: %v", err)
				}
				return
			}
			if err != nil || plan.Services["database_app"] == nil || plan.previewApp("app").Database != "postgres" {
				t.Fatalf("expected the Project's managed database: %v", err)
			}
		})
	}
}

// TestSourceDatabasePerApp keeps the root setting independent of a sibling
// App's component when the Project has no driver manifest.
func TestSourceDatabasePerApp(t *testing.T) {
	for _, tc := range []struct{ name, source, wantError string }{
		{"components", "", ""},
		{"explicit root", "DB_DRIVER=mysql\n", ""},
		{"root alias", "DB_DRIVER=mariadb\n", ""},
		{"explicit manifest", "DB_DRIVER=mysql\nDB_SUPPORTED_DRIVERS=mysql,postgres\n", ""},
		{"excluded sibling", "DB_DRIVER=mysql\nDB_SUPPORTED_DRIVERS=mysql\n", "database_postgres"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writePreviewFixture(t, "cli, web_api, docker, database_mysql")
			raw, err := os.ReadFile(".goforj.yml")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(".goforj.yml", append(raw, "  reports:\n    components: [cli, web_api, database_postgres]\n"...), 0600); err != nil {
				t.Fatal(err)
			}
			if tc.source != "" {
				if err := os.WriteFile(".env.example", []byte(tc.source), 0600); err != nil {
					t.Fatal(err)
				}
			}
			plan, err := planDeployment()
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) || !strings.Contains(err.Error(), "DB_SUPPORTED_DRIVERS") {
					t.Fatalf("missing sibling driver instructions: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			checkGeneratedDrivers(t, plan.dbDrivers)
			if !slices.Equal(plan.dbDrivers, []string{"mysql", "postgres", "sqlite"}) {
				t.Fatalf("compiled drivers: %v", plan.dbDrivers)
			}
			for name, want := range map[string]string{"app": "mysql", "reports": "postgres"} {
				if got := plan.previewApp(name); got.Database != want || got.DatabaseOwner != "compose" {
					t.Errorf("%s uses %s/%s, want %s/compose", name, got.Database, got.DatabaseOwner, want)
				}
			}
		})
	}
}
