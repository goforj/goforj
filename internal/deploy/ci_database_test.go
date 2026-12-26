package deploy

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestEphemeralDatabasePasswords rejects disposable credentials before any host or build tools run.
func TestEphemeralDatabasePasswords(t *testing.T) {
	const key = "FORJ_APP_APP_DB_PASSWORD"
	for _, tc := range []struct {
		name, components, environment string
		missing                       bool
	}{
		{"missing", "database_postgres", "APP_NAME=fixture\n", true},
		{"empty", "database_mysql", key + "=\n", true},
		{"provided", "database_postgres", key + "=fixture-password\n", false},
		{"sqlite", "database_sqlite", "APP_NAME=fixture\n", false},
		{"external", "database_postgres", "DB_HOST=db.private\nDB_PORT=5432\nDB_DATABASE=app\nDB_USERNAME=app\nDB_PASSWORD=fixture-password\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writePreviewFixture(t, "cli, web_api, docker, "+tc.components)
			t.Setenv(ephemeralDeploymentEnvironment, "1")
			if err := os.MkdirAll(deploymentDir, 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(deploymentDir, ".env")
			if err := os.WriteFile(path, []byte(tc.environment), 0600); err != nil {
				t.Fatal(err)
			}
			plan, err := planDeployment()
			if tc.missing {
				if err == nil || !strings.Contains(err.Error(), key) || !strings.Contains(err.Error(), "FORJ_PRODUCTION_ENV") {
					t.Fatalf("missing CI password guidance: %v", err)
				}
				for _, dry := range []bool{true, false} {
					cmd := Cmd{Host: "ops@host", Provision: true, DryRun: dry}
					if err := cmd.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "FORJ_PRODUCTION_ENV") {
						t.Fatalf("deployment reached host tools before rejecting missing CI passwords: %v", err)
					}
				}
			} else if err != nil || len(plan.newPasswordKeys) != 0 {
				t.Fatalf("unexpected CI credential generation: %v", err)
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != tc.environment {
				t.Fatalf("planning changed the production environment: %v", err)
			}
		})
	}
}

// TestEphemeralCredentialGeneration preserves durable local generation and names every missing CI key.
func TestEphemeralCredentialGeneration(t *testing.T) {
	for _, ephemeral := range []string{"", "1"} {
		t.Run("ephemeral="+ephemeral, func(t *testing.T) {
			t.Setenv(ephemeralDeploymentEnvironment, ephemeral)
			dir := t.TempDir()
			path := filepath.Join(dir, ".env")
			const environment = "APP_NAME=fixture\nFORJ_APP_OTHER_DB_PASSWORD=retained-fixture\n"
			if err := os.WriteFile(path, []byte(environment), 0600); err != nil {
				t.Fatal(err)
			}
			stack := newDeploymentStack("fixture")
			stack.passwordKeys = map[string]string{"database_app": "FORJ_APP_APP_DB_PASSWORD", "database_admin": "FORJ_APP_ADMIN_DB_PASSWORD", "database_other": "FORJ_APP_OTHER_DB_PASSWORD"}
			err := stack.ensureCredentials(dir)
			data, readErr := os.ReadFile(path)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if ephemeral == "1" {
				if err == nil || !strings.Contains(err.Error(), "FORJ_APP_ADMIN_DB_PASSWORD, FORJ_APP_APP_DB_PASSWORD") || strings.Contains(err.Error(), "retained-fixture") || string(data) != environment {
					t.Fatalf("CI must reject all missing keys without disclosing values or changing the file: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if missing, err := stack.missingDatabasePasswords(dir); err != nil || len(missing) != 0 || !strings.Contains(string(data), "FORJ_APP_OTHER_DB_PASSWORD=retained-fixture") {
				t.Fatalf("durable environment lost credential generation or an existing password: %v", err)
			}
		})
	}
}

// TestDeploymentWorkflowDatabasePreflight exercises actual planning under the generated script's process scope.
func TestDeploymentWorkflowDatabasePreflight(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX runner fixture")
	}
	for _, supplied := range []bool{false, true} {
		t.Run(fmt.Sprint(supplied), func(t *testing.T) {
			dir := t.TempDir()
			config := "project_name: Fixture\nmodule_name: example.com/fixture\nrender:\n  components: [cli, web_api, database_postgres, docker]\n"
			if err := os.WriteFile(filepath.Join(dir, ".goforj.yml"), []byte(config), 0600); err != nil {
				t.Fatal(err)
			}
			fixture := "#!/bin/bash\nexec \"$FORJ_TEST_BINARY\" -test.run='^TestDeploymentWorkflowDatabaseHelper$'\n"
			if err := os.WriteFile(filepath.Join(dir, "forj"), []byte(fixture), 0700); err != nil {
				t.Fatal(err)
			}
			environment := "APP_NAME=fixture"
			if supplied {
				environment += "\nFORJ_APP_APP_DB_PASSWORD=fixture-password"
			}
			cmd := exec.CommandContext(t.Context(), "bash", "-c", deploymentWorkflowScript)
			cmd.Dir = dir
			cmd.Env = []string{"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH"), "FORJ_HOST=deploy@host", "FORJ_REVISION=revision", "FORJ_PRODUCTION_ENV=" + environment, "FORJ_TEST_BINARY=" + os.Args[0], "FORJ_DEPLOY_TEST_HELPER=1"}
			output, err := cmd.CombinedOutput()
			if supplied && err != nil || !supplied && (err == nil || !strings.Contains(string(output), "FORJ_PRODUCTION_ENV") || !strings.Contains(string(output), "FORJ_APP_APP_DB_PASSWORD")) {
				t.Fatalf("unexpected generated script result: %v: %s", err, output)
			}
			if strings.Contains(string(output), "fixture-password") {
				t.Fatal("script disclosed a credential")
			}
			if _, err := os.Stat(filepath.Join(dir, deploymentDir, ".env")); !os.IsNotExist(err) {
				t.Fatal("workflow retained its temporary environment")
			}
		})
	}
}

// TestDeploymentWorkflowDatabaseHelper runs inside the generated workflow instead of contacting a host.
func TestDeploymentWorkflowDatabaseHelper(t *testing.T) {
	if os.Getenv("FORJ_DEPLOY_TEST_HELPER") != "1" {
		return
	}
	plan, err := planDeployment()
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.ensureCredentials(deploymentDir); err != nil {
		t.Fatal(err)
	}
}
