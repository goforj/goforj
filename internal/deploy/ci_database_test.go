package deploy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCIDatabasePasswords allows a fresh CI build to initialize credentials
// for new databases because the deployment host retains them across jobs.
func TestCIDatabasePasswords(t *testing.T) {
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
			t.Setenv("CI", "true")
			if err := os.MkdirAll(deploymentDir, 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(deploymentDir, ".env")
			if err := os.WriteFile(path, []byte(tc.environment), 0600); err != nil {
				t.Fatal(err)
			}
			plan, err := planDeployment()
			if err != nil {
				t.Fatal(err)
			}
			if generate := plan.newPasswordKeys["database_app"] == key; generate != tc.missing {
				t.Fatalf("unexpected CI password plan %v", plan.newPasswordKeys)
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != tc.environment {
				t.Fatalf("planning changed the production environment: %v", err)
			}
		})
	}
}

// TestCICredentialGeneration ensures CI never rotates existing database credentials.
func TestCICredentialGeneration(t *testing.T) {
	t.Setenv("CI", "true")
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

	if err != nil {
		t.Fatal(err)
	}
	if missing, err := stack.missingDatabasePasswords(dir); err != nil || len(missing) != 0 || !strings.Contains(string(data), "FORJ_APP_OTHER_DB_PASSWORD=retained-fixture") {
		t.Fatalf("durable environment lost credential generation or an existing password: %v", err)
	}
}
