package deploy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"goforj.dev/internal/compose"
)

// TestExternalDatabaseSettingsGuidance keeps first-deploy errors actionable for each App without exposing input values.
func TestExternalDatabaseSettingsGuidance(t *testing.T) {
	for _, driver := range []string{"postgres", "mysql"} {
		for _, app := range []string{"app", "db", "db-child"} {
			for _, field := range []string{"all", "DB_HOST", "DB_PORT", "DB_DATABASE", "DB_USERNAME", "DB_PASSWORD", "invalid port", "zero port", "large port"} {
				t.Run(driver+"/"+app+"/"+field, func(t *testing.T) {
					settings := productionDatabaseFixture(driver)
					path := writeDatabaseSelectionFixture(t, driver, driver, settings)
					// Local external ownership must require explicit production credentials even on the first deployment.
					if err := os.WriteFile(".env", []byte(settings), 0600); err != nil {
						t.Fatal(err)
					}
					want := databaseKey(app, field)
					var lines []string
					for line := range strings.SplitSeq(settings, "\n") {
						key, _, _ := strings.Cut(line, "=")
						if field == "all" && strings.HasPrefix(key, databaseKey(app, "DB_")) || key == want {
							continue
						}
						lines = append(lines, line)
					}
					if field == "DB_HOST" {
						lines = append(lines, want+"=")
					} else if strings.Contains(field, "port") {
						want = databaseKey(app, "DB_PORT")
						value := map[string]string{"invalid port": "private-invalid-port", "zero port": "0", "large port": "65536"}[field]
						lines = append(lines, want+"="+value)
					} else if field == "all" {
						want = databaseKey(app, "DB_HOST")
						if app == "app" {
							path = ""
						}
					}
					if path != "" {
						if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0600); err != nil {
							t.Fatal(err)
						}
					}
					for _, preview := range []bool{true, false} {
						var err error
						if preview {
							_, err = (Cmd{Target: "production", EnvFile: path}).previewPlan(t.Context())
						} else {
							_, err = planTargetInputs(".", "production", &releaseWork{dir: "release"}, path)
						}
						if err == nil {
							t.Fatal("incomplete external settings accepted")
						}
						for _, hint := range []string{want, "App secrets", "private file outside Git", "forj deploy --env-file PATH", "forj deploy:settings --out DIR", "edit DIR/.env", "--env-file DIR/.env", "same --target"} {
							if !strings.Contains(err.Error(), hint) {
								t.Errorf("missing %q in %v", hint, err)
							}
						}
						for _, key := range []string{"DB_HOST", "DB_PORT", "DB_DATABASE", "DB_USERNAME", "DB_PASSWORD"} {
							if !strings.Contains(err.Error(), databaseKey(app, key)) {
								t.Errorf("missing required App key %s in %v", key, err)
							}
						}
						for _, secret := range []string{"production.invalid", "fixture-secret", "private-invalid-port"} {
							if strings.Contains(err.Error(), secret) {
								t.Fatal("error disclosed a production input")
							}
						}
						if strings.Contains(field, "port") && !strings.Contains(err.Error(), "between 1 and 65535") {
							t.Fatalf("invalid port lost its constraint: %v", err)
						}
					}
					for _, dir := range []string{deploymentDir, "release"} {
						if _, err := os.Stat(dir); !os.IsNotExist(err) {
							t.Fatalf("validation created deployment state at %s: %v", dir, err)
						}
					}
				})
			}
		}
	}
}

// TestExternalDatabaseInitialSettings keeps valid first-deploy files usable without a previous bundle or managed database.
func TestExternalDatabaseInitialSettings(t *testing.T) {
	for _, driver := range []string{"postgres", "mysql"} {
		t.Run(driver, func(t *testing.T) {
			settings := productionDatabaseFixture(driver)
			path := writeDatabaseSelectionFixture(t, driver, driver, settings)
			if err := os.WriteFile(".env", []byte(settings), 0600); err != nil {
				t.Fatal(err)
			}
			plan, err := (Cmd{Target: "production", EnvFile: path}).previewPlan(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			for _, app := range []string{"app", "db", "db-child"} {
				if got := plan.previewApp(app); got.DatabaseOwner != "external" || got.Database != driver {
					t.Fatalf("incorrect first-deploy connection for %s: %+v", app, got)
				}
				for _, service := range []string{app, "migrate_" + app} {
					env := plan.Services[service]["environment"].(map[string]string)
					for _, key := range []string{"DB_HOST", "DB_PORT", "DB_DATABASE", "DB_USERNAME", "DB_PASSWORD"} {
						if env[key] != compose.FileValue(databaseKey(app, key)) {
							t.Fatalf("%s did not use its production %s", service, key)
						}
					}
				}
			}
			if len(plan.passwordKeys) != 0 {
				t.Fatal("external database required a managed password")
			}
			if _, err := os.Stat(filepath.Join("deploy", "production")); !os.IsNotExist(err) {
				t.Fatal("preview created deployment state")
			}
		})
	}
}
