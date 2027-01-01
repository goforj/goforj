//go:build integration && docker

package deploy

import (
	"context"
	"crypto/rand"
	"os"
	"strings"
	"testing"
	"time"

	"goforj.dev/internal/compose"
	"gopkg.in/yaml.v3"
)

// TestManagedDatabaseVolumes verifies the catalog images against real data before and after Compose down.
func TestManagedDatabaseVolumes(t *testing.T) {
	for _, driver := range []string{"postgres", "mysql"} {
		t.Run(driver, func(t *testing.T) {
			t.Chdir(t.TempDir())
			const volume = "database_app"
			stack := newDeploymentStack("forj-db-" + strings.ToLower(rand.Text()))
			stack.Volumes[volume] = deploymentVolume{}
			service, err := databaseService(driver, volume, "fixture-only")
			if err != nil {
				t.Fatal(err)
			}
			other := "postgres"
			if driver == "postgres" {
				other = "mysql"
				// Hold the socket-only bootstrap server open across the first readiness check.
				if err := os.WriteFile("init.sql", []byte("SELECT pg_sleep(6);\n"), 0644); err != nil {
					t.Fatal(err)
				}
				service["volumes"] = append(service["volumes"].([]string), "./init.sql:/docker-entrypoint-initdb.d/init.sql:ro")
			}
			stack.Services[volume] = service
			data, err := yaml.Marshal(stack)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile("compose.yaml", data, 0600); err != nil {
				t.Fatal(err)
			}
			run := func(args ...string) string {
				t.Helper()
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
				defer cancel()
				cmd := compose.Docker(ctx, nil, append([]string{"compose", "-p", stack.Name, "-f", "compose.yaml"}, args...)...)
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("compose %s: %v\n%s", args[0], err, out)
				}
				return strings.TrimSpace(string(out))
			}
			t.Cleanup(func() { run("down", "--volumes") })
			query := func(sql string) string {
				t.Helper()
				script := `MYSQL_PWD="$MARIADB_PASSWORD" mariadb -u app -BN app -e "$1"`
				if driver == "postgres" {
					script = `PGPASSWORD="$POSTGRES_PASSWORD" psql -h 127.0.0.1 -U app -d app -Atq -v ON_ERROR_STOP=1 -c "$1"`
				}
				return run("exec", "-T", volume, "sh", "-ec", script, "query", sql)
			}
			run("up", "--detach", "--wait")
			query("CREATE TABLE witness (id INT PRIMARY KEY); INSERT INTO witness VALUES (314159);")
			for _, state := range []string{"running", "removed"} {
				if state == "removed" {
					run("down")
				}
				if err := (deploymentPlan{deploymentStack: &stack}).checkExistingVolumes(t.Context(), nil); err != nil {
					t.Fatalf("%s: same engine rejected: %v", state, err)
				}
				stack.Services[volume] = map[string]any{"image": other}
				err := (deploymentPlan{deploymentStack: &stack}).checkExistingVolumes(t.Context(), nil)
				if err == nil || !strings.Contains(err.Error(), "cannot be started with "+other) {
					t.Fatalf("%s: missing engine mismatch: %v", state, err)
				}
				stack.Services[volume] = service
			}
			if out := run("up", "--detach", "--wait"); strings.Contains(out, "data will be lost") {
				t.Fatal("ordinary restart offered to recreate the volume")
			}
			if got := query("SELECT id FROM witness"); got != "314159" {
				t.Fatalf("changed data after restart: %s", got)
			}
		})
	}
}
