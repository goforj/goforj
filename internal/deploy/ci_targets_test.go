package deploy

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"goforj.dev/internal/commandtest"
	"goforj.dev/internal/testkit"
	"gopkg.in/yaml.v3"
)

// TestDeploymentWorkflowMultipleTargets keeps production and named workflows independent in either order.
func TestDeploymentWorkflowMultipleTargets(t *testing.T) {
	for _, first := range []string{"production", "staging"} {
		t.Run(first, func(t *testing.T) {
			writePreviewFixture(t, "cli, web_api")
			order := []string{"production", "staging", "preview_2", "2-preview"}
			if first == "staging" {
				order[0], order[1] = order[1], order[0]
			}
			saved := make(map[string]string)
			for _, target := range order {
				cmd := CICmd{On: "push", Branch: "main", Target: target}
				if err := cmd.Run(t.Context()); err != nil {
					t.Fatal(err)
				}
				path := ".github/workflows/forj-deploy.yml"
				if target != "production" {
					path = ".github/workflows/forj-deploy-" + target + ".yml"
				}
				data, err := os.ReadFile(path)
				if err != nil || !strings.Contains(string(data), "environment: "+target) {
					t.Fatalf("missing %s workflow: %s: %v", target, data, err)
				}
				saved[path] = string(data)
				cmd.On, cmd.Workflow = "success", "missing"
				err = cmd.Run(t.Context())
				if err == nil || !strings.Contains(err.Error(), "mv -i '"+path+"' '"+filepath.Base(path)+".backup'") {
					t.Fatalf("incorrect regeneration hint: %v", err)
				}
				for path, before := range saved {
					after, err := os.ReadFile(path)
					if err != nil || string(after) != before {
						t.Fatalf("changed existing workflow %s: %v", path, err)
					}
				}
			}
		})
	}
}

// TestDeploymentWorkflowExistingTarget avoids duplicate jobs without relocating older or renamed workflows.
func TestDeploymentWorkflowExistingTarget(t *testing.T) {
	for _, project := range []string{".", "services/shop front"} {
		for _, filename := range []string{"forj-deploy.yml", "custom-deploy.yaml", "custom $(echo staging).yaml"} {
			for _, sameProject := range []bool{true, false} {
				t.Run(project+"/"+filename+"/"+map[bool]string{true: "same", false: "other"}[sameProject], func(t *testing.T) {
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
					cmd := CICmd{On: "push", Branch: "main", Target: "staging"}
					directory := strings.TrimPrefix(project, ".")
					if !sameProject {
						directory = "services/another-project"
					}
					before, err := cmd.workflow(directory)
					if err != nil {
						t.Fatal(err)
					}
					before = []byte(strings.Replace(string(before), "--target staging", `--target "staging"`, 1))
					before = []byte(strings.Replace(string(before), "name: Deploy staging", "name: Custom staging", 1))
					if filename == "forj-deploy.yml" {
						before = []byte(strings.Replace(string(before), "environment: staging", "environment: {name: staging, url: https://staging.example.com}", 1))
					}
					existing := filepath.Join(root, ".github/workflows", filename)
					if err := os.MkdirAll(filepath.Dir(existing), 0755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(existing, before, 0644); err != nil {
						t.Fatal(err)
					}
					err = cmd.Run(t.Context())
					generated, _, locationErr := deploymentWorkflowLocation(t.Context(), "staging")
					if locationErr != nil {
						t.Fatal(locationErr)
					}
					_, statErr := os.Stat(generated)
					if sameProject {
						if err == nil || !strings.Contains(err.Error(), filename+" already exists") || !strings.Contains(err.Error(), filename+".backup") || !os.IsNotExist(statErr) {
							t.Fatalf("duplicate deployment: %v, generated: %v", err, statErr)
						}
					} else if err != nil || statErr != nil {
						t.Fatalf("another Project blocked generation: %v, generated: %v", err, statErr)
					}
					after, err := os.ReadFile(existing)
					if err != nil || string(after) != string(before) {
						t.Fatalf("existing workflow changed: %v", err)
					}
				})
			}
		}
	}
}

// TestDeploymentWorkflowManualFiles preserves manual workflows and unrelated targets without treating them as duplicates.
func TestDeploymentWorkflowManualFiles(t *testing.T) {
	for _, file := range []string{"forj-deploy.yml", "forj-deploy-staging.yml", "manual.yaml"} {
		t.Run(file, func(t *testing.T) {
			writePreviewFixture(t, "cli, web_api")
			path := filepath.Join(".github/workflows", file)
			if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
				t.Fatal(err)
			}
			const manual = `name: Manual staging
on: push
jobs:
  deploy:
    environment: staging
    steps:
      - id: custom_deploy
        run: |
          args=(--target staging --revision "$FORJ_REVISION" --no-interaction --json)
          forj deploy "${args[@]}"
`
			if err := os.WriteFile(path, []byte(manual), 0644); err != nil {
				t.Fatal(err)
			}
			cmd := CICmd{On: "push", Branch: "main", Target: "staging"}
			err := cmd.Run(t.Context())
			if file == "forj-deploy-staging.yml" {
				if err == nil || !strings.Contains(err.Error(), "already exists") {
					t.Fatalf("overwrote manual destination: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			after, err := os.ReadFile(path)
			if err != nil || string(after) != manual {
				t.Fatalf("manual workflow changed: %v", err)
			}
		})
	}
}

// TestDeploymentCIFilenameHelp makes both stable output paths discoverable before generation.
func TestDeploymentCIFilenameHelp(t *testing.T) {
	var helpErr error
	output := testkit.CaptureStdout(t, func() {
		_, helpErr = commandtest.Parse(t.Context(), []string{"deploy:ci", "--help"}, &CICmd{})
	})
	if helpErr != nil {
		t.Fatal(helpErr)
	}
	for _, want := range []string{".github/workflows/forj-deploy.yml", ".github/workflows/forj-deploy-<target>.yml"} {
		if !strings.Contains(output, want) {
			t.Fatalf("missing %q in help: %s", want, output)
		}
	}
}

// TestDeploymentWorkflowOccupiedTargetPath preserves a different target even when it occupies the requested filename.
func TestDeploymentWorkflowOccupiedTargetPath(t *testing.T) {
	for _, target := range []string{"production", "staging"} {
		t.Run(target, func(t *testing.T) {
			writePreviewFixture(t, "cli, web_api")
			other := CICmd{On: "push", Branch: "main", Target: "preview"}
			before, err := other.workflow("")
			if err != nil {
				t.Fatal(err)
			}
			path := deploymentWorkflowTargetPath(target)
			if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, before, 0644); err != nil {
				t.Fatal(err)
			}
			cmd := CICmd{On: "push", Branch: "main", Target: target}
			if err := cmd.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "already exists") || !strings.Contains(err.Error(), "inside .github/workflows") || strings.Contains(err.Error(), ".backup") {
				t.Fatalf("expected guidance that keeps the other target enabled: %v", err)
			}
			after, err := os.ReadFile(path)
			if err != nil || string(after) != string(before) {
				t.Fatalf("another target was changed: %v", err)
			}
			if _, err := os.Stat(deploymentWorkflowTargetPath("preview")); !os.IsNotExist(err) {
				t.Fatalf("another target was relocated: %v", err)
			}
		})
	}
}

// TestDeploymentWorkflowGateExcludesDeployments keeps one target's deployment
// from becoming the suggested prerequisite for a second deployment.
func TestDeploymentWorkflowGateExcludesDeployments(t *testing.T) {
	writePreviewFixture(t, "cli, web_api")
	cmd := CICmd{Target: "production", Branch: "main", On: "push"}
	if err := cmd.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	cmd.Target, cmd.On, cmd.Workflow = "staging", "success", "CI"
	if err := cmd.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "Add a push build workflow") || strings.Contains(err.Error(), "Deploy production") {
		t.Fatalf("wrong build suggestion: %v", err)
	}
}

// TestDeploymentWorkflowStableTarget identifies generated deployments independently
// of shell quoting, environment labels, filenames and command customizations.
func TestDeploymentWorkflowStableTarget(t *testing.T) {
	validID := regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_-]*$`)
	for _, target := range []string{"production", "staging", "2-preview", "preview_2", strings.Repeat("a", 63)} {
		t.Run(target, func(t *testing.T) {
			cmd := CICmd{Target: target, On: "push", Branch: "main"}
			body, err := cmd.workflow("services/shop front")
			if err != nil {
				t.Fatal(err)
			}
			edited := strings.Replace(string(body), "--target "+target, "--target "+`"`+target+`"`, 1)
			edited = strings.Replace(edited, "environment: "+target, "environment: {name: custom, url: https://example.com}", 1)
			var workflow localWorkflow
			if err := yaml.Unmarshal([]byte(edited), &workflow); err != nil {
				t.Fatal(err)
			}
			id := workflow.Jobs["deploy"].Steps[1].ID
			if id != "forj_deploy_"+target || !validID.MatchString(id) {
				t.Fatalf("invalid generated step ID %q", id)
			}
			if !workflow.deploys("services/shop front", target) || !workflow.deploys("", "") {
				t.Fatal("customized generated deployment was not identified")
			}
			if workflow.deploys("services/another", target) || workflow.deploys("services/shop front", "other") {
				t.Fatal("unrelated Project or target was identified as duplicate")
			}
			// The identifier remains authoritative when an operator rewrites the shell.
			edited = strings.Replace(edited, `forj deploy "${args[@]}"`, `exec forj deploy "${args[@]}"`, 1)
			if err := yaml.Unmarshal([]byte(edited), &workflow); err != nil {
				t.Fatal(err)
			}
			if !workflow.deploys("services/shop front", target) {
				t.Fatal("rewritten shell lost the structured identity")
			}
		})
	}
}
