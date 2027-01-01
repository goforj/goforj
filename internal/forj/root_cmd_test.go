package forj

import (
	"strings"
	"testing"

	"goforj.dev/internal/commandtest"
	"goforj.dev/internal/testkit"
)

// TestDeploymentCommands exercises both source entry points before any Docker access.
func TestDeploymentCommands(t *testing.T) {
	root := RootCmd{}
	if _, err := commandtest.Parse(t.Context(), []string{"deploy:render", "--arch", "amd64"}, root.CommandList()...); err != nil || root.DeployRenderCmd.Arch != "amd64" {
		t.Fatalf("render: %v", err)
	}
	if _, err := commandtest.Parse(t.Context(), []string{"deploy", "--json", "--host", "user@host:2222", "--provision", "--grant-docker-access"}, root.CommandList()...); err != nil || root.DeployCmd.Host != "user@host:2222" || !root.DeployCmd.JSON || !root.DeployCmd.Provision || !root.DeployCmd.GrantDockerAccess {
		t.Fatalf("deploy: %v", err)
	}
	if _, err := commandtest.Parse(t.Context(), []string{"deploy:render", "--arch", "unknown"}, root.CommandList()...); err == nil {
		t.Fatal("accepted an unsupported platform")
	}
}

// TestDeploymentCommandHelp keeps the full workflow discoverable before configuring a Project or Docker.
func TestDeploymentCommandHelp(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PATH", t.TempDir())
	for name, examples := range map[string][]string{
		"use":             {"forj use production", "forj ps", "forj use staging about", "forj use local", "forj deploy:status", "forj use staging deploy:status", "forj use staging deploy --dry-run", "forj use staging --no-interaction restart", "forj deploy --target staging --no-interaction"},
		"deploy":          {"forj deploy --dry-run", "forj use --help", "forj use production --help", "--publish 9000:7000/udp", "choices: loopback, external", "forj deploy:unroute"},
		"deploy:render":   {"forj deploy:render --arch amd64", "deploy/production", ".env", "run forj deploy and confirm", "forj --confirm PROJECT deploy", "volume checks"},
		"deploy:status":   {"forj deploy:status --json", "forj deploy:status --logs"},
		"deploy:settings": {"forj deploy:settings --target production", "--out", "--env-file", "Back up App files", "deploy:status for routes"},
		"deploy:rollback": {"forj deploy:status", "migrations"},
		"deploy:unroute":  {"Clear FORJ_DOMAIN", "FORJ_INGRESS", "deploy.yaml", "forj deploy --domain", "plain HTTP", "--publish none", "retry forj deploy:unroute"},
		"deploy:ci":       {".github/workflows/forj-deploy.yml", "forj deploy:ci --on push", "deploy.yaml", "FORJ_DOMAIN", "FORJ_PUBLISH", "release history stay on the Docker host"},
		"deploy:listen":   {"forj deploy:listen owner/shop", "FORJ_WEBHOOK_SECRET", "127.0.0.1:9417/deploy"},
		"host:provision":  {"forj host:provision deploy@server.example.com --dry-run", "passwordless sudo", "just the Compose plugin", "without changing group membership"},
	} {
		t.Run(name, func(t *testing.T) {
			root := RootCmd{}
			output := testkit.CaptureStdout(t, func() {
				if err := commandtest.Execute(t.Context(), []string{name, "--help"}, root.CommandList()...); err != nil {
					t.Fatal(err)
				}
			})
			for _, example := range examples {
				if !strings.Contains(output, example) {
					t.Errorf("missing %q in %s", example, output)
				}
			}
		})
	}
}
