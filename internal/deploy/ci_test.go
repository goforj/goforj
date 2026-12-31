package deploy

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"goforj.dev/internal/commandtest"
	"goforj.dev/internal/deploy/targets"
	"goforj.dev/internal/testkit"
	"gopkg.in/yaml.v3"
)

// TestWorkflowSettings keeps host overrides optional and production secrets off runners.
func TestWorkflowSettings(t *testing.T) {
	var out strings.Builder
	target := targets.Target{Host: "ops@host:2222", Domain: "shop.example.com", Ingress: "external", Publish: []string{"9000:app:3000/tcp"}}
	printWorkflowSettings(&out, "production", target)
	for _, want := range []string{"targets.production.host", "Optional variable", "FORJ_HOST", target.Host, "FORJ_INGRESS", "Leave FORJ_DOMAIN and FORJ_PUBLISH unset"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in %s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "FORJ_PRODUCTION_ENV") {
		t.Fatal("workflow requires production secrets on runner")
	}
	if strings.Contains(out.String(), target.Domain) || strings.Contains(out.String(), target.Publish[0]) {
		t.Fatal("workflow recommended copying shared routes into permanent overrides")
	}
	out.Reset()
	printWorkflowSettings(&out, "production", targets.Target{Host: "invalid host"})
	if strings.Contains(out.String(), "invalid host") || strings.Contains(out.String(), "FORJ_PUBLISH") {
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
			if strings.Contains(string(data), "FORJ_PRODUCTION_ENV") || strings.Contains(job.Steps[1].Run, "deploy/production/.env") {
				t.Fatal("workflow transfers production secrets to the runner")
			}
			if workflow.On[tc.event] == nil || len(job.Steps) != 2 {
				t.Fatal("missing event or steps")
			}
			if job.Steps[0].With["submodules"] != "recursive" {
				t.Fatal("checkout must include pinned submodule dependencies")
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
test -z "${_FORJ_DEPLOY_EPHEMERAL_ENV+x}"
test ! -e deploy/production/.env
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
				"FORJ_HOST=deploy@host", "FORJ_REVISION=revision",
				"FORJ_DOMAIN=" + tc.domain, "FORJ_INGRESS=" + tc.ingress, "FORJ_PUBLISH=" + tc.ports, "RESULT=" + tc.result}
			output, err := cmd.CombinedOutput()
			if (err != nil) != (tc.result == "1") || string(output) != "deploy\n--target\nproduction\n--revision\nrevision\n--no-interaction\n--json\n--host\ndeploy@host\n"+tc.extra {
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
		branch  string
	}{
		{"{push: {branches: ['release/*']}}", false, "main"},
		{"{push: {branches: ['**', '!main']}}", false, "main"},
		{"{push: {branches-ignore: ['**']}}", false, "main"},
		{"{push: {branches: ['**', '!main', main]}}", true, "main"},
		{"{push: {branches: ['@(main|stable)']}}", false, "main"},
		{"push", true, "stable"},
		{"[pull_request, push]", true, "stable"},
		{"{push: null}", true, "stable"},
		{"{push: {paths: [src/**]}}", true, "stable"},
		{"{push: {branches: [stable, main]}}", true, "stable"},
		{"{push: {branches: ['release/*']}}", false, "stable"},
		{"{push: {branches: ['sta*']}}", true, "stable"},
		{"{push: {branches: ['**', '!stable']}}", false, "stable"},
		{"{push: {branches: ['**', '!stable', stable]}}", true, "stable"},
		{"{push: {branches-ignore: ['**']}}", false, "stable"},
		{"{push: {branches-ignore: [draft]}}", true, "stable"},
		{"{push: {branches-ignore: [stable]}}", false, "stable"},
		{"{push: {branches: [main]}}", false, "stable"},
		{"{push: {tags: ['v*']}}", false, "stable"},
		{"{push: {tags-ignore: ['v*']}}", false, "stable"},
		{"{pull_request: {}}", false, "stable"},
		{"{push: disabled}", false, "stable"},
		{"[pull_request, release]", false, "stable"},
		{"pull_request", false, "stable"},
		{"null", false, "stable"},
		{"[invalid", false, "stable"},
	} {
		t.Run(tc.trigger+"/"+tc.branch, func(t *testing.T) {
			writePreviewFixture(t, "cli, web_api")
			dir := filepath.Dir(deploymentWorkflowPath)
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "build.yaml"), []byte("name: Build and test\non: "+tc.trigger+"\n"), 0644); err != nil {
				t.Fatal(err)
			}
			cmd := CICmd{On: "success", Branch: tc.branch, Workflow: "Build and test"}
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
	if err := cmd.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "--workflow 'Project tests' --target 'production' --branch 'stable'") {
		t.Fatalf("missing build name and production branch: %v", err)
	}
	cmd.Workflow = "Project tests"
	if err := cmd.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	cmd.Workflow = "no longer here"
	if err := cmd.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "already exists") || !strings.Contains(err.Error(), "mv -i '.github/workflows/forj-deploy.yml' 'forj-deploy.yml.backup'") || !strings.Contains(err.Error(), "rerun the same forj deploy:ci command") || !strings.Contains(err.Error(), "reapply your customizations") {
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
	if err := os.WriteFile(".goforj.yml", []byte("project_name: shop\nmodule_name: example.com/shop\n"), 0600); err != nil {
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
	for _, invalid := range []CICmd{{On: "push", Branch: "*"}, {On: "success", Branch: "main"}, {On: "unsupported", Branch: "main"}, {On: "push", Branch: "main", Target: "invalid target"}} {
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
				if err := os.WriteFile(".goforj.yml", []byte("project_name: shop\nmodule_name: example.com/shop\n"), 0600); err != nil {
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
				generated, _, err := deploymentWorkflowLocation(t.Context(), "production")
				if err != nil {
					t.Fatal(err)
				}
				workflowPath = generated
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
			if err := os.WriteFile(".goforj.yml", []byte("project_name: shop\nmodule_name: example.com/shop\n"), 0600); err != nil {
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

// TestDeploymentWorkflowSharedTarget deploys from a clean runner without host settings or secret files.
func TestDeploymentWorkflowSharedTarget(t *testing.T) {
	dir := t.TempDir()
	const fixture = `#!/bin/bash
set -eu
test ! -e deploy/production/.env
test -z "${FORJ_PRODUCTION_ENV+x}"
printf '%s\n' "$@"
`
	if err := os.WriteFile(filepath.Join(dir, "forj"), []byte(fixture), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "deploy.yaml"), []byte("targets:\n  production:\n    host: ops@host\n"), 0644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "bash", "-c", deploymentWorkflowScript)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH"), "FORJ_REVISION=tested-revision"}
	output, err := cmd.CombinedOutput()
	if err != nil || string(output) != "deploy\n--target\nproduction\n--revision\ntested-revision\n--no-interaction\n--json\n" {
		t.Fatalf("shared target arguments: %s: %v", output, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "deploy")); !os.IsNotExist(err) {
		t.Fatalf("runner created deployment state: %v", err)
	}
	cmd = exec.CommandContext(t.Context(), "bash", "-c", deploymentWorkflowScript)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH")}
	if output, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(output), "Missing revision") {
		t.Fatalf("missing revision reached deploy: %s: %v", output, err)
	}
}

// TestDeploymentWorkflowInvalidTarget leaves the workflow absent when shared destinations are invalid.
func TestDeploymentWorkflowInvalidTarget(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile(".goforj.yml", []byte("project_name: shop\nmodule_name: example.com/shop\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("deploy.yaml", []byte("targets: [invalid]\n"), 0644); err != nil {
		t.Fatal(err)
	}
	c := CICmd{On: "push", Branch: "main"}
	if err := c.Run(t.Context()); err == nil {
		t.Fatal("invalid targets accepted")
	}
	if _, err := os.Stat(deploymentWorkflowPath); !os.IsNotExist(err) {
		t.Fatalf("created workflow before validating targets: %v", err)
	}
}

// TestDeploymentCITargetSelection keeps generation aligned with deployment defaults without contacting Docker.
func TestDeploymentCITargetSelection(t *testing.T) {
	for _, tc := range []struct {
		name, requested, active, selectionHost, ci, config, want, failure string
	}{
		{name: "new project", want: "production"},
		{name: "new staging", requested: "staging", want: "staging"},
		{name: "only shared target", config: "staging: {host: ops@staging}", want: "staging"},
		{name: "selected", active: "staging", config: "production: {host: ops@production}\n  staging: {host: ops@staging}", want: "staging"},
		{name: "explicit", requested: "production", active: "staging", config: "production: {host: ops@production}\n  staging: {host: ops@staging}", want: "production"},
		{name: "ambiguous", config: "production: {host: ops@production}\n  staging: {host: ops@staging}", failure: "choose a deployment target"},
		{name: "unknown", requested: "missing", config: "production: {host: ops@production}", failure: "no target"},
		{name: "invalid name", requested: "${{ vars.TARGET }}", failure: "target name"},
		{name: "local", requested: "local", failure: "local is reserved"},
		{name: "missing selection", active: "staging", failure: "no target"},
		{name: "changed selection", active: "staging", selectionHost: "ops@old", config: "staging: {host: ops@staging}", failure: "destination for staging changed"},
		{name: "CI ignores selection", active: "staging", ci: "true", config: "production: {host: ops@production}", want: "production"},
		{name: "context", config: "staging: {context: staging-engine}", want: "staging"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writePreviewFixture(t, "cli, web_api")
			if tc.config != "" {
				if err := os.WriteFile("deploy.yaml", []byte("targets:\n  "+tc.config+"\n"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			if tc.active != "" {
				host := tc.selectionHost
				if host == "" {
					host = "ops@" + tc.active
				}
				if err := targets.Select(targets.Selection{Name: tc.active, Project: "app-24-hours-" + tc.active, Host: host, Daemon: "fixture-daemon"}); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("CI", tc.ci)
			// Invalid local environments must not be loaded or copied into the workflow.
			if err := os.WriteFile(".env", []byte("PRIVATE_TOKEN=do-not-copy\ninvalid [\n"), 0600); err != nil {
				t.Fatal(err)
			}
			cmd := CICmd{}
			args := []string{"deploy:ci", "--on", "push"}
			if tc.requested != "" {
				args = append(args, "--target", tc.requested)
			}
			if _, err := commandtest.Parse(t.Context(), args, &cmd); err != nil {
				t.Fatal(err)
			}
			var runErr error
			output := testkit.CaptureStdout(t, func() { runErr = cmd.Run(t.Context()) })
			if tc.failure != "" {
				if runErr == nil || !strings.Contains(runErr.Error(), tc.failure) {
					t.Fatalf("expected %q: %v", tc.failure, runErr)
				}
				if _, err := os.Stat(deploymentWorkflowPath); !os.IsNotExist(err) {
					t.Fatalf("created workflow after rejecting target: %v", err)
				}
				return
			}
			if runErr != nil {
				t.Fatal(runErr)
			}
			data, err := os.ReadFile(deploymentWorkflowTargetPath(tc.want))
			if err != nil {
				t.Fatal(err)
			}
			var workflow struct {
				Name string
				Jobs map[string]struct {
					Environment string
					Concurrency map[string]any
					Steps       []struct{ Name, Run string }
				}
			}
			if err := yaml.Unmarshal(data, &workflow); err != nil {
				t.Fatal(err)
			}
			job := workflow.Jobs["deploy"]
			if workflow.Name != "Deploy "+tc.want || job.Environment != tc.want || job.Concurrency["group"] != "forj-"+tc.want || len(job.Steps) != 2 || job.Steps[1].Name != workflow.Name || !strings.Contains(job.Steps[1].Run, "args=(--target "+tc.want+" --revision") {
				t.Fatalf("workflow does not pin %s: %s", tc.want, data)
			}
			for _, want := range []string{"GitHub environment · " + tc.want, "targets." + tc.want} {
				if !strings.Contains(output, want) {
					t.Errorf("missing %q in %s", want, output)
				}
			}
			if strings.Contains(string(data)+output, "do-not-copy") {
				t.Fatal("local secret copied into workflow or output")
			}
			if tc.name == "context" && (!strings.Contains(output, "staging-engine") || strings.Contains(output, "FORJ_HOST")) {
				t.Fatalf("Docker context settings are misleading: %s", output)
			}
			if tc.config == "" {
				command := "forj deploy"
				if tc.want == "staging" {
					command = "forj deploy --target staging --host USER@HOST"
				}
				if !strings.Contains(output, "Create targets."+tc.want+" with "+command+"\n") {
					t.Fatalf("first deploy needs a usable bootstrap command: %s", output)
				}
			} else if strings.Contains(output, "Create targets.") {
				t.Fatalf("existing deployment asked to bootstrap again: %s", output)
			}
			if tc.config == "" {
				if _, err := os.Stat("deploy.yaml"); !os.IsNotExist(err) {
					t.Fatalf("generation wrote shared destinations: %v", err)
				}
			}
		})
	}
}

// TestDeploymentWorkflowNamedTargetArguments verifies the generated script pins staging on a fresh runner.
func TestDeploymentWorkflowNamedTargetArguments(t *testing.T) {
	cmd := CICmd{Target: "staging", On: "push", Branch: "staging"}
	data, err := cmd.workflow("")
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		Jobs map[string]struct{ Steps []struct{ Run string } }
	}
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	fixture := "#!/bin/bash\nset -eu\ntest ! -e deploy/staging/.env\nprintf '%s\\n' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "forj"), []byte(fixture), 0700); err != nil {
		t.Fatal(err)
	}
	run := exec.CommandContext(t.Context(), "bash", "-c", workflow.Jobs["deploy"].Steps[1].Run)
	run.Dir = dir
	run.Env = []string{"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH"), "FORJ_REVISION=tested-revision"}
	output, err := run.CombinedOutput()
	if err != nil || string(output) != "deploy\n--target\nstaging\n--revision\ntested-revision\n--no-interaction\n--json\n" {
		t.Fatalf("staging runner arguments: %s: %v", output, err)
	}
}

// TestDeploymentCITargetGateHints keeps the chosen destination in build-gate recovery commands.
func TestDeploymentCITargetGateHints(t *testing.T) {
	writePreviewFixture(t, "cli, web_api")
	if err := os.WriteFile("deploy.yaml", []byte("targets:\n  staging: {host: ops@staging}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(deploymentWorkflowPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "checks.yml"), []byte("name: Checks\non: push\n"), 0644); err != nil {
		t.Fatal(err)
	}
	cmd := CICmd{On: "success", Branch: "stable", Workflow: "CI", Target: "staging"}
	err := cmd.Run(t.Context())
	for _, want := range []string{"forj deploy:ci --workflow 'Checks' --target 'staging' --branch 'stable'", "forj deploy:ci --on push --target 'staging' --branch 'stable'"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("missing recovery command %q: %v", want, err)
		}
	}
}
