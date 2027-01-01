//go:build !windows

package deploy

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestDeploymentTrafficCI keeps disposable traffic coverage required by the public integration check.
func TestDeploymentTrafficCI(t *testing.T) {
	raw, err := os.ReadFile("../../.github/workflows/test.yml")
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		Jobs map[string]struct {
			Needs    yaml.Node
			Env      map[string]string
			Strategy struct {
				Matrix struct{ Fixture []string }
			}
			Steps []struct {
				If, Run, Uses string
				Env           map[string]string
			}
		}
	}
	if err := yaml.Unmarshal(raw, &workflow); err != nil {
		t.Fatal(err)
	}
	traffic := workflow.Jobs["deployment-traffic"]
	if !slices.Equal(traffic.Strategy.Matrix.Fixture, []string{"ports", "https", "sqlite"}) ||
		!trafficCINeeds(traffic.Needs, "framework-build") || traffic.Env["DOCKER_CONTEXT"] != "default" || traffic.Env["GOWORK"] != "off" {
		t.Fatal("traffic fixtures must use separate disposable runners and the shared framework build")
	}
	var ports, https, build, install bool
	for _, step := range traffic.Steps {
		switch {
		case strings.Contains(step.Run, "bash scripts/test-compose-ports.sh"):
			ports = step.If == "matrix.fixture == 'ports'"
		case strings.Contains(step.Run, "bash scripts/test-compose-deployment.sh"):
			https = step.If == "matrix.fixture != 'ports'" && strings.Contains(step.Run, "args+=(--sqlite)") && strings.Contains(step.Run, "ingress.id")
		case strings.Contains(step.Run, "go mod download"):
			build = step.If == "matrix.fixture != 'ports'" && strings.Contains(step.Run, nativeIngress.path+"@"+nativeIngress.version) &&
				strings.Contains(step.Run, nativeIngress.sum) && strings.Contains(step.Run, nativeIngress.modSum) &&
				strings.Contains(step.Run, "jq -e") && strings.Contains(step.Run, "docker build --iidfile")
		case strings.Contains(step.Run, "FORJ_INTEGRATION_FORJ_PATH="):
			install = true
		}
	}
	if !ports || !https || !build || !install {
		t.Fatal("traffic coverage must reuse the CLI, verify ingress source checksums and exercise both HTTPS modes")
	}
	integration := workflow.Jobs["integration"]
	if !trafficCINeeds(integration.Needs, "deployment-traffic") {
		t.Fatal("integration must wait for traffic coverage")
	}
	for _, step := range integration.Steps {
		if step.Env["TRAFFIC_RESULT"] != "${{ needs.deployment-traffic.result }}" {
			continue
		}
		for _, status := range []string{"success", "failure", "cancelled", "skipped", ""} {
			t.Run("traffic_"+status, func(t *testing.T) {
				cmd := exec.Command("bash", "-c", step.Run)
				cmd.Env = []string{"SHARD_RESULT=success", "CHECK_RESULT=success", "EDITOR_RESULT=success", "READINESS_RESULT=success", "TEAM_RESULT=success", "TRAFFIC_RESULT=" + status}
				output, err := cmd.CombinedOutput()
				if (err == nil) != (status == "success") {
					t.Fatalf("traffic status %q: %v\n%s", status, err, output)
				}
			})
		}
		return
	}
	t.Fatal("integration must reject unsuccessful traffic coverage")
}

// trafficCINeeds accepts both scalar and list dependencies used by GitHub Actions.
func trafficCINeeds(node yaml.Node, dependency string) bool {
	return node.Value == dependency || slices.ContainsFunc(node.Content, func(item *yaml.Node) bool {
		return item.Value == dependency
	})
}

// TestDeploymentTrafficScripts preserves local builds and the occupied-daemon safeguards used in CI.
func TestDeploymentTrafficScripts(t *testing.T) {
	for _, name := range []string{"test-compose-ports.sh", "test-compose-deployment.sh"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join("..", "..", "scripts", name)
			if output, err := exec.Command("bash", "-n", path).CombinedOutput(); err != nil {
				t.Fatalf("shell syntax: %v\n%s", err, output)
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			body := string(raw)
			wants := []string{"cp \"$FORJ_INTEGRATION_FORJ_PATH\" \"$work/forj\"", "go build -o \"$work/forj\" ./cmd/forj", "Refusing", "com.docker.compose.project=$fixture"}
			if name == "test-compose-deployment.sh" {
				wants = append(wants, "docker network create --internal", "caddy@sha256:", "INGRESS_ACME_DIRECTORY=https://issuer.lab.test/acme/local/directory", "Use an isolated Docker daemon without forj-ingress or forj-proxy.")
			}
			for _, want := range wants {
				if !strings.Contains(body, want) {
					t.Errorf("missing fixture contract %q", want)
				}
			}
		})
	}
}
