package deploy

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"goforj.dev/internal/commandtest"
	"gopkg.in/yaml.v3"
)

// TestWorkflowSettings distinguishes required GitHub settings from optional saved routes.
func TestWorkflowSettings(t *testing.T) {
	var out strings.Builder
	for _, host := range []string{"", "invalid host"} {
		out.Reset()
		deploymentTarget{Host: host, Ingress: "loopback"}.printWorkflowSettings(&out)
		got := out.String()
		for _, hint := range []string{"production", "Variable  FORJ_HOST", "user@host", "Secret    FORJ_PRODUCTION_ENV", "deploy/production/.env"} {
			if !strings.Contains(got, hint) {
				t.Errorf("missing %q in %s", hint, got)
			}
		}
		if strings.Count(got, "FORJ_") != 2 || strings.Contains(got, "invalid host") {
			t.Fatalf("unexpected settings: %s", got)
		}
	}
	out.Reset()
	target := deploymentTarget{Host: "ops@host:2222", Domain: "shop.example.com", Ingress: "loopback", Publish: "9000:app:3000/tcp"}
	target.printWorkflowSettings(&out)
	for key, value := range map[string]string{"FORJ_HOST": target.Host, "FORJ_DOMAIN": target.Domain, "FORJ_PUBLISH": target.Publish} {
		if !strings.Contains(strings.Join(strings.Fields(out.String()), " "), "Variable "+key+" "+value) {
			t.Errorf("missing %s in %s", key, out.String())
		}
	}
	for _, mode := range []string{"native", "pooled", "loopback"} {
		out.Reset()
		deploymentTarget{Domain: "shop.example.com", Ingress: mode}.printWorkflowSettings(&out)
		if strings.Contains(out.String(), "FORJ_INGRESS") {
			t.Fatalf("obsolete routing choice in workflow settings: %s", out.String())
		}
	}
	out.Reset()
	deploymentTarget{Ingress: "external"}.printWorkflowSettings(&out)
	if !strings.Contains(out.String(), "FORJ_INGRESS         external") {
		t.Fatal(out.String())
	}

}

// TestDeploymentWorkflow checks that every trigger releases exactly the checkout selected by the event.
func TestDeploymentWorkflow(t *testing.T) {
	for _, tc := range []struct{ on, event, sha string }{
		{"success", "workflow_run", "github.event.workflow_run.head_sha"},
		{"push", "push", "github.sha"},
		{"release", "release", "github.sha"},
	} {
		t.Run(tc.on, func(t *testing.T) {
			cmd := CICmd{}
			if _, err := commandtest.Parse(t.Context(), []string{"deploy:ci", "--on", tc.on}, &cmd); err != nil {
				t.Fatal(err)
			}
			data, err := cmd.workflow("")
			if err != nil {
				t.Fatal(err)
			}
			var workflow struct {
				On          map[string]any
				Concurrency any
				Jobs        map[string]struct {
					Concurrency map[string]any
					If          string
					Steps       []struct {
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
			if workflow.Concurrency != nil || job.Concurrency["group"] != "forj-production" || job.Concurrency["queue"] != "max" || job.Concurrency["cancel-in-progress"] != false {
				t.Fatal("deployment jobs must queue without evicting pending or running deployments")
			}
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
test "${_FORJ_DEPLOY_EPHEMERAL_ENV:-}" = "1"
test "$(cat deploy/production/.env)" = "APP_ENV=production"
printf '%s\n' "$@"
exit "$RESULT"`
	for _, tc := range []struct{ name, domain, ingress, ports, result, extra string }{
		{name: "private", result: "0"},
		{"managed", "api.example.com", "", "", "0", "--domain\napi.example.com\n"},
		{"loopback", "shop.example.com", "loopback", "9000:7000,9000:game:7000/udp", "0", "--domain\nshop.example.com\n--ingress=loopback\n--publish=9000:7000,9000:game:7000/udp\n"},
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

// TestDeploymentWorkflowGate ensures a missing build never becomes an unconditional push deployment.
func TestDeploymentWorkflowGate(t *testing.T) {
	for _, tc := range []struct {
		trigger string
		match   bool
	}{
		{"push", true},
		{"[pull_request, push]", true},
		{"{push: null}", true},
		{"{push: {paths: [src/**]}}", true},
		{"{push: {branches: [stable, main]}}", true},
		{"{push: {branches: ['release/*']}}", true},
		{"{push: {branches-ignore: [draft]}}", true},
		{"{push: {branches-ignore: [stable]}}", false},
		{"{push: {branches: [main]}}", false},
		{"{push: {tags: ['v*']}}", false},
		{"{push: {tags-ignore: ['v*']}}", false},
		{"{pull_request: {}}", false},
		{"{push: disabled}", false},
		{"[pull_request, release]", false},
		{"pull_request", false},
		{"null", false},
		{"[invalid", false},
	} {
		t.Run(tc.trigger, func(t *testing.T) {
			writePreviewFixture(t, "cli, web_api")
			dir := filepath.Dir(deploymentWorkflowPath)
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "build.yaml"), []byte("name: Build and test\non: "+tc.trigger+"\n"), 0644); err != nil {
				t.Fatal(err)
			}
			cmd := CICmd{On: "success", Branch: "stable", Workflow: "Build and test"}
			err := cmd.Run(t.Context())
			_, stat := os.Stat(deploymentWorkflowPath)
			if tc.match && (err != nil || stat != nil) || !tc.match && (err == nil || !os.IsNotExist(stat)) {
				t.Fatalf("wrong gate for %q: %v, workflow: %v", tc.trigger, err, stat)
			}
		})
	}
}

// TestDeploymentWorkflowSetup checks the recommended commands before and after installing a build.
func TestDeploymentWorkflowSetup(t *testing.T) {
	writePreviewFixture(t, "cli, web_api")
	cmd := CICmd{On: "success", Workflow: "CI", Branch: "main"}
	err := cmd.Run(t.Context())
	if err == nil || !strings.Contains(err.Error(), "Add a push build workflow") || strings.Contains(err.Error(), "--workflow Tests") || !strings.Contains(err.Error(), "--on push") {
		t.Fatalf("missing setup hint: %v", err)
	}
	dir := filepath.Dir(deploymentWorkflowPath)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("created a workflows directory: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "nested.yml"), 0755); err != nil {
		t.Fatal(err)
	}
	for file, name := range map[string]string{"checks.yml": "Project tests", "notes.txt": "CI"} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte("name: "+name+"\non: push\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	cmd.Branch = "stable"
	if err := cmd.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "--workflow 'Project tests' --branch 'stable'") {
		t.Fatalf("missing build name and production branch: %v", err)
	}
	cmd.Workflow = "Project tests"
	if err := cmd.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	cmd.Workflow = "no longer here"
	if err := cmd.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "already exists") || !strings.Contains(err.Error(), "mv -i '.github/workflows/forj-deploy.yml' forj-deploy.yml.backup") || !strings.Contains(err.Error(), "rerun the same forj deploy:ci command") || !strings.Contains(err.Error(), "reapply your customizations") {
		t.Fatalf("lost the existing file warning: %v", err)
	}
}

// TestDeploymentWorkflowOwnership keeps existing user workflows intact.
func TestDeploymentWorkflowOwnership(t *testing.T) {
	t.Chdir(t.TempDir())
	cmd := CICmd{On: "push", Branch: "main"}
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
	if err := cmd.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "forj-deploy.yml.backup") {
		t.Fatalf("missing safe regeneration instructions: %v", err)
	}
	data, err := os.ReadFile(deploymentWorkflowPath)
	if err != nil || !strings.Contains(string(data), "push:") {
		t.Fatal("workflow changed")
	}
	for _, invalid := range []CICmd{{On: "push", Branch: "*"}, {On: "success", Branch: "main"}, {On: "unsupported", Branch: "main"}} {
		if _, err := invalid.workflow(""); err == nil {
			t.Fatalf("accepted %+v", invalid)
		}
	}
}

// TestDeploymentWorkflowGitLocation keeps nested Projects' workflows discoverable by GitHub.
func TestDeploymentWorkflowGitLocation(t *testing.T) {
	for _, project := range []string{".", "services/shop", "services/shop front"} {
		for _, trigger := range []string{"success", "push", "release"} {
			t.Run(project+"/"+trigger, func(t *testing.T) {
				root := t.TempDir()
				t.Chdir(root)
				if out, err := exec.Command("git", "init", "--quiet").CombinedOutput(); err != nil {
					t.Fatalf("initialize Git: %v: %s", err, out)
				}
				if err := os.MkdirAll(project, 0755); err != nil {
					t.Fatal(err)
				}
				t.Chdir(filepath.Join(root, project))
				if err := os.WriteFile(".goforj.yml", nil, 0600); err != nil {
					t.Fatal(err)
				}
				workflowPath := filepath.Join(root, deploymentWorkflowPath)
				if err := os.MkdirAll(filepath.Dir(workflowPath), 0755); err != nil {
					t.Fatal(err)
				}
				cmd := CICmd{On: trigger, Branch: "main", Workflow: "CI"}
				if trigger == "success" {
					if project != "." {
						if err := os.MkdirAll(".github/workflows", 0755); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(".github/workflows/ci.yml", []byte("name: CI\non: push\n"), 0644); err != nil {
							t.Fatal(err)
						}
					}
					gateDir, err := filepath.Rel(filepath.Join(root, project), filepath.Dir(workflowPath))
					if err != nil {
						t.Fatal(err)
					}
					if err := cmd.Run(t.Context()); err == nil || !strings.Contains(err.Error(), gateDir) {
						t.Fatalf("missing repository workflow guidance: %v", err)
					}
					if err := os.WriteFile(filepath.Join(filepath.Dir(workflowPath), "ci.yml"), []byte("name: CI\non: push\n"), 0644); err != nil {
						t.Fatal(err)
					}
				}
				if err := cmd.Run(t.Context()); err != nil {
					t.Fatal(err)
				}
				data, err := os.ReadFile(workflowPath)
				if err != nil {
					t.Fatal(err)
				}
				var workflow struct {
					Jobs map[string]struct {
						Defaults any
						Steps    []struct {
							Directory string `yaml:"working-directory"`
						}
					}
				}
				if err := yaml.Unmarshal(data, &workflow); err != nil {
					t.Fatal(err)
				}
				job := workflow.Jobs["deploy"]
				want := project
				if want == "." {
					want = ""
				}
				if len(job.Steps) != 2 || job.Steps[0].Directory != "" || job.Steps[1].Directory != want || job.Defaults != nil {
					t.Fatalf("incorrect deployment directory: %+v", job)
				}
				cmd.On, cmd.Workflow = "success", "missing"
				if err := cmd.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "already exists") {
					t.Fatalf("lost existing workflow protection: %v", err)
				}
				after, err := os.ReadFile(workflowPath)
				if err != nil || string(after) != string(data) {
					t.Fatal("existing workflow changed")
				}
				if project != "." {
					if _, err := os.Stat(deploymentWorkflowPath); !os.IsNotExist(err) {
						t.Fatalf("created a Project-local workflow: %v", err)
					}
				}
			})
		}
	}
}

// TestDeploymentWorkflowUnsafeProject rejects paths interpreted as expressions or substitutions by Actions.
func TestDeploymentWorkflowUnsafeProject(t *testing.T) {
	for _, project := range []string{"${{ github.repository }}", "$SHOP", "$(echo shop)", "`echo shop`", "shop\nfront", "shop\rfront"} {
		t.Run(project, func(t *testing.T) {
			if runtime.GOOS == "windows" && strings.ContainsAny(project, "\r\n") {
				t.Skip("Windows filenames cannot contain control characters")
			}
			root := t.TempDir()
			t.Chdir(root)
			if out, err := exec.Command("git", "init", "--quiet").CombinedOutput(); err != nil {
				t.Fatalf("initialize Git: %v: %s", err, out)
			}
			if err := os.Mkdir(project, 0755); err != nil {
				t.Fatal(err)
			}
			t.Chdir(filepath.Join(root, project))
			if err := os.WriteFile(".goforj.yml", nil, 0600); err != nil {
				t.Fatal(err)
			}
			cmd := CICmd{On: "push", Branch: "main"}
			if err := cmd.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "Project path") {
				t.Fatalf("accepted unsafe directory: %v", err)
			}
			if _, err := os.Stat(filepath.Join(root, deploymentWorkflowPath)); !os.IsNotExist(err) {
				t.Fatalf("created a workflow: %v", err)
			}
		})
	}
}
