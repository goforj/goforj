package deploy

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestDeploymentWorkflowProjectKey keeps nested identities stable, bounded and
// distinct even when safe paths share a filename slug or case-insensitive name.
func TestDeploymentWorkflowProjectKey(t *testing.T) {
	if got := deploymentWorkflowProjectKey("services/shop"); got != "services.shop" {
		t.Fatalf("changed stable Project identity: %q", got)
	}
	valid := regexp.MustCompile(`^([a-z0-9_.-]{1,80}|project\+[0-9a-f]{16})$`)
	seen := make(map[string]string)
	for _, project := range []string{
		"services/shop", "services-shop", "services/shop front", "services/shop-front",
		"services/Shop", "services.shop", "services/shop2", "日本語", "!!!",
		strings.Repeat("long/", 30) + "one", strings.Repeat("long/", 30) + "two",
	} {
		key := deploymentWorkflowProjectKey(project)
		if !valid.MatchString(key) || key != deploymentWorkflowProjectKey("./"+project+"/") {
			t.Fatalf("unstable or unsafe key for %q: %q", project, key)
		}
		if previous, exists := seen[key]; exists {
			t.Fatalf("%q and %q share identity %q", project, previous, key)
		}
		seen[key] = project
	}
}

// TestDeploymentWorkflowMultipleProjects generates both targets for independent
// Projects without changing existing jobs or sharing concurrency groups.
func TestDeploymentWorkflowMultipleProjects(t *testing.T) {
	for _, rootFirst := range []bool{true, false} {
		t.Run(map[bool]string{true: "root first", false: "root last"}[rootFirst], func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			if out, err := exec.Command("git", "init", "--quiet").CombinedOutput(); err != nil {
				t.Fatalf("initialize Git: %v: %s", err, out)
			}
			projects := []string{".", "services/shop", "services-shop", "services/shop front"}
			if !rootFirst {
				projects = append(projects[1:], ".")
			}
			saved := make(map[string]string)
			groups := make(map[string]string)
			for _, project := range projects {
				dir := filepath.Join(root, project)
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
				t.Chdir(dir)
				if err := os.WriteFile(".goforj.yml", []byte("project_name: shop\nmodule_name: example.com/shop\n"), 0600); err != nil {
					t.Fatal(err)
				}
				for _, target := range []string{"production", "staging"} {
					cmd := CICmd{On: "push", Branch: "main", Target: target}
					if err := cmd.Run(t.Context()); err != nil {
						t.Fatalf("generate %s/%s: %v", project, target, err)
					}
					path, location, err := deploymentWorkflowLocation(t.Context(), target)
					if err != nil {
						t.Fatal(err)
					}
					if project == "services/shop" && filepath.Base(path) != "forj-deploy.services.shop."+target+".yml" {
						t.Fatalf("changed nested filename: %s", path)
					}
					body, err := os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					var workflow struct {
						Name string
						Jobs map[string]struct {
							Concurrency map[string]any
							Steps       []struct {
								Directory string `yaml:"working-directory"`
							}
						}
					}
					if err := yaml.Unmarshal(body, &workflow); err != nil {
						t.Fatal(err)
					}
					wantName := "Deploy " + target
					if project != "." {
						wantName += " (" + project + ")"
					}
					job := workflow.Jobs["deploy"]
					if workflow.Name != wantName || job.Steps[1].Directory != location || job.Concurrency["queue"] != "max" || job.Concurrency["cancel-in-progress"] != false {
						t.Fatalf("incorrect workflow for %s/%s: %s", project, target, body)
					}
					group := strings.ToLower(job.Concurrency["group"].(string))
					if previous, exists := groups[group]; exists {
						t.Fatalf("%s/%s shares concurrency with %s", project, target, previous)
					}
					groups[group] = project + "/" + target
					absolute, err := filepath.Abs(path)
					if err != nil {
						t.Fatal(err)
					}
					saved[absolute] = string(body)
					cmd.On = "release"
					if err := cmd.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "already exists") {
						t.Fatalf("duplicate workflow allowed: %v", err)
					}
					for file, before := range saved {
						after, err := os.ReadFile(file)
						if err != nil || string(after) != before {
							t.Fatalf("changed %s: %v", file, err)
						}
					}
				}
			}
			files, err := os.ReadDir(filepath.Join(root, ".github/workflows"))
			if err != nil || len(files) != 8 {
				t.Fatalf("expected eight independent workflows: %v, %v", files, err)
			}
		})
	}
}

// TestDeploymentWorkflowPriorNestedProject preserves earlier unqualified and
// renamed files while refusing a duplicate deployment for the same Project.
func TestDeploymentWorkflowPriorNestedProject(t *testing.T) {
	for _, filename := range []string{"forj-deploy.yml", "renamed-production.yaml"} {
		t.Run(filename, func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			if out, err := exec.Command("git", "init", "--quiet").CombinedOutput(); err != nil {
				t.Fatalf("initialize Git: %v: %s", err, out)
			}
			const project = "services/shop"
			if err := os.MkdirAll(project, 0755); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(root, ".github/workflows", filename)
			if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
				t.Fatal(err)
			}
			const prior = `name: Custom production
on: push
jobs:
  deploy:
    concurrency: {group: forj-production}
    steps:
      - id: forj_deploy_production
        working-directory: services/shop
        run: exec forj deploy --target production
`
			if err := os.WriteFile(path, []byte(prior), 0644); err != nil {
				t.Fatal(err)
			}
			t.Chdir(filepath.Join(root, project))
			if err := os.WriteFile(".goforj.yml", []byte("project_name: shop\nmodule_name: example.com/shop\n"), 0600); err != nil {
				t.Fatal(err)
			}
			cmd := CICmd{On: "success", Workflow: "missing", Branch: "main", Target: "production"}
			if err := cmd.Run(t.Context()); err == nil || !strings.Contains(err.Error(), filename+" already exists") || !strings.Contains(err.Error(), filename+".backup") {
				t.Fatalf("prior workflow lost duplicate protection: %v", err)
			}
			generated, _, err := deploymentWorkflowLocation(t.Context(), "production")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(generated); !os.IsNotExist(err) {
				t.Fatalf("generated duplicate: %v", err)
			}
			after, err := os.ReadFile(path)
			if err != nil || string(after) != prior {
				t.Fatalf("changed prior workflow: %v", err)
			}
		})
	}
}
