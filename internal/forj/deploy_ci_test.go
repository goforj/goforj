package forj

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"goforj.dev/internal/commandtest"
	"gopkg.in/yaml.v3"
)

// TestDeploymentWorkflow checks that every trigger releases exactly the checkout selected by the event.
func TestDeploymentWorkflow(t *testing.T) {
	for _, tc := range []struct{ on, event, sha string }{
		{"success", "workflow_run", "github.event.workflow_run.head_sha"},
		{"push", "push", "github.sha"},
		{"release", "release", "github.sha"},
	} {
		t.Run(tc.on, func(t *testing.T) {
			root := RootCmd{}
			if _, err := commandtest.Parse(t.Context(), []string{"deploy:ci", "--on", tc.on}, root.CommandList()...); err != nil {
				t.Fatal(err)
			}
			data, err := root.DeployCICmd.workflow()
			if err != nil {
				t.Fatal(err)
			}
			var workflow struct {
				On   map[string]any
				Jobs map[string]struct {
					If    string
					Steps []struct {
						With map[string]any
						Env  map[string]string
						Run  string
					}
				}
			}
			if err := yaml.Unmarshal(data, &workflow); err != nil {
				t.Fatal(err)
			}
			job := workflow.Jobs["deploy"]
			if workflow.On[tc.event] == nil || len(job.Steps) != 2 {
				t.Fatal("missing event or steps")
			}
			ref := job.Steps[0].With["ref"]
			if job.Steps[1].Env["FORJ_INGRESS"] != "${{ vars.FORJ_INGRESS }}" || !strings.Contains(job.Steps[1].Run, `args+=("--ingress=$FORJ_INGRESS")`) {
				t.Fatal("deployment workflow lost the ingress mode")
			}
			if job.Steps[1].Env["FORJ_PUBLISH"] != "${{ vars.FORJ_PUBLISH }}" || !strings.Contains(job.Steps[1].Run, `args+=("--publish=$FORJ_PUBLISH")`) {
				t.Fatal("the workflow must forward optional port mappings as one quoted argument")
			}
			wantRef := "refs/heads/main"
			if tc.on == "release" {
				wantRef = "${{ github.sha }}"
			}
			if ref != wantRef || job.Steps[1].Env["FORJ_REVISION"] != "${{ "+tc.sha+" }}" || job.Steps[0].With["persist-credentials"] != false {
				t.Fatal("checkout and deploy revision mismatch")
			}
			if tc.on == "success" {
				for _, guard := range []string{"conclusion == 'success'", "event == 'push'", "head_repository.full_name == github.repository"} {
					if !strings.Contains(job.If, guard) {
						t.Fatalf("missing condition %q", guard)
					}
				}
			}
			if err := exec.Command("bash", "-n", "-c", job.Steps[1].Run).Run(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestDeploymentWorkflowArguments runs the generated Bash with a local CLI fixture and disposable settings.
func TestDeploymentWorkflowArguments(t *testing.T) {
	const fixture = `#!/bin/bash
set -eu
test -z "${FORJ_PRODUCTION_ENV+x}"
test "$(cat deploy/production/.env)" = "APP_ENV=production"
printf '%s\n' "$@"
exit "$RESULT"`
	for _, tc := range []struct{ name, domain, ingress, ports, result, extra string }{
		{name: "private", result: "0"},
		{"pooled", "api.example.com", "pooled", "", "0", "--domain\napi.example.com\n--ingress=pooled\n"},
		{"native", "shop.example.com", "native", "9000:7000,9000:game:7000/udp", "0", "--domain\nshop.example.com\n--ingress=native\n--publish=9000:7000,9000:game:7000/udp\n"},
		{"withdraw", "", "external", "none", "0", "--ingress=external\n--publish=none\n"},
		{"failed", "", "", "9000", "1", "--publish=9000\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "forj"), []byte(fixture), 0700); err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(t.Context(), "bash", "-c", deploymentWorkflowScript)
			cmd.Dir = dir
			cmd.Env = []string{"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH"),
				"FORJ_HOST=deploy@host", "FORJ_REVISION=revision", "FORJ_PRODUCTION_ENV=APP_ENV=production",
				"FORJ_DOMAIN=" + tc.domain, "FORJ_INGRESS=" + tc.ingress, "FORJ_PUBLISH=" + tc.ports, "RESULT=" + tc.result}
			output, err := cmd.CombinedOutput()
			if (err != nil) != (tc.result == "1") || string(output) != "deploy\n--host\ndeploy@host\n--revision\nrevision\n--json\n"+tc.extra {
				t.Fatalf("unexpected deployment arguments: %s %v", output, err)
			}
			if _, err := os.Stat(filepath.Join(dir, deploymentDir, ".env")); !os.IsNotExist(err) {
				t.Fatal("workflow left production settings on the runner")
			}
		})
	}
}

// TestDeploymentWorkflowOwnership keeps existing user workflows intact.
func TestDeploymentWorkflowOwnership(t *testing.T) {
	t.Chdir(t.TempDir())
	cmd := DeployCICmd{On: "push", Branch: "main"}
	if err := cmd.Run(t.Context()); err == nil {
		t.Fatal("wrote outside a Project")
	}
	if err := os.WriteFile(".goforj.yml", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	cmd.On = "release"
	if err := cmd.Run(t.Context()); err == nil {
		t.Fatal("overwrote existing workflow")
	}
	data, err := os.ReadFile(deploymentWorkflowPath)
	if err != nil || !strings.Contains(string(data), "push:") {
		t.Fatal("workflow changed")
	}
	for _, invalid := range []DeployCICmd{{On: "push", Branch: "*"}, {On: "success", Branch: "main"}, {On: "unsupported", Branch: "main"}} {
		if _, err := invalid.workflow(); err == nil {
			t.Fatalf("accepted %+v", invalid)
		}
	}
}
