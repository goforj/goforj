package deploy

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"goforj.dev/command"
	"goforj.dev/console"
	"goforj.dev/internal/clioutput"
	"goforj.dev/internal/deploy/targets"
	"gopkg.in/yaml.v3"
)

// CICmd creates a reviewable workflow without changing repository settings or uploading secrets.
type CICmd struct {
	Target   string
	On       string
	Branch   string
	Workflow string
}

// Define defaults to deploying only after a successful build on the selected branch.
func (c *CICmd) Define(cmd *command.Command) {
	cmd.Name("deploy:ci").Summary("Generate a GitHub Actions deployment workflow")
	cmd.Description(`By default, deploy after the CI workflow succeeds on a push to main.
The build workflow in .github/workflows must accept pushes to the selected branch.
  forj deploy:ci
  forj deploy:ci --workflow Tests --branch stable
  forj deploy:ci --on push
  forj deploy:ci --on release
  forj deploy:ci --target staging --branch staging

Review and commit .github/workflows/forj-deploy.yml for production, or
.github/workflows/forj-deploy-<target>.yml for a named target.
Nested Projects qualify filenames and concurrency with their repository location.
Use a trusted self-hosted runner labeled forj-deploy and commit deploy.yaml with
the selected destination. The target defaults to the active selection, the only
shared target, or production for a new Project. Pass --target to choose explicitly.
The workflow reads deploy.yaml. FORJ_HOST can change the SSH login at the same
address. FORJ_INGRESS overrides the proxy mode. FORJ_DOMAIN and FORJ_PUBLISH
explicitly publish routes on every run. Clear the corresponding GitHub
environment variable before withdrawing a domain or port.

Production secrets and release history stay on the Docker host. A fresh runner
does not need a copy of deploy/<target>/.env.`)
	cmd.Flag(&c.Target).Help("Target in deploy.yaml, defaulting to the active selection")
	cmd.Flag(&c.On).Default("success").In("push", "success", "release").Help("Trigger on push, successful workflow or published release")
	cmd.Flag(&c.Branch).Default("main").Help("Branch for push and success triggers")
	cmd.Flag(&c.Workflow).Default("CI").Help("Exact name of the workflow that must succeed")
}

const deploymentWorkflowPath = ".github/workflows/forj-deploy.yml"

// Run creates a single workflow and leaves existing customizations untouched.
func (c *CICmd) Run(ctx context.Context) error {
	destination, err := resolveDestination(c.Target, firstTargetAllowed)
	if err != nil {
		return err
	}
	path, project, err := deploymentWorkflowLocation(ctx, destination.name)
	if err != nil {
		return err
	}
	c.Target = destination.name
	data, err := c.workflow(project)
	if err != nil {
		return err
	}
	if err := c.checkWorkflow(path, project); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if errors.Is(err, os.ErrExist) {
		return occupiedWorkflowPath(path)
	}
	if err != nil {
		return err
	}
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	console.Successf("Created %s", path)
	if c.On == "success" {
		console.Infof("Deploy after %q succeeds on a push to %s", c.Workflow, c.Branch)
	}
	console.Infof("Use a trusted self-hosted runner labeled forj-deploy with forj, Docker Compose and Project build tools")
	printWorkflowSettings(os.Stdout, c.Target, destination.shared)
	console.Infof("Review and commit %s to enable deployments", path)
	return nil
}

// printWorkflowSettings lists optional overrides while keeping production secrets on the host.
func printWorkflowSettings(out io.Writer, name string, target targets.Target) {
	host := "SSH destination (user@host)"
	if _, err := deploymentDockerArgs(target.Host); err == nil && target.Host != "" {
		host = target.Host
	}
	fmt.Fprintln(out, "\nGitHub environment · "+name)
	switch {
	case target.Context != "":
		fmt.Fprintln(out, "  Commit deploy.yaml with targets."+name+".context")
		fmt.Fprintln(out, "  Configure Docker context "+target.Context+" on the runner")
	case target.Host != "":
		fmt.Fprintln(out, "  Commit deploy.yaml with targets."+name+".host")
		fmt.Fprintln(out, "  Give the runner SSH access to "+host)
		fmt.Fprintln(out, "  Optional variable  FORJ_HOST            "+host)
	default:
		command := "forj deploy"
		if name != "production" {
			command += " --target " + name + " --host USER@HOST"
		}
		fmt.Fprintln(out, "  Create targets."+name+" with "+command)
		fmt.Fprintln(out, "  Commit deploy.yaml and give the runner access to that destination")
	}
	if target.Ingress == "external" {
		fmt.Fprintln(out, "  Optional variable  FORJ_INGRESS         "+target.Ingress)
	}
	if target.Domain != "" || len(target.Publish) != 0 {
		fmt.Fprintln(out, "  Leave FORJ_DOMAIN and FORJ_PUBLISH unset to respect routes withdrawn on the host")
	}
	fmt.Fprintln(out)
}

// occupiedWorkflowPath keeps unrelated deployments enabled if they use the requested filename.
func occupiedWorkflowPath(path string) error {
	return fmt.Errorf("%s already exists. To keep that workflow enabled, give it a different .yml filename inside .github/workflows and rerun forj deploy:ci", path)
}

// deploymentWorkflowExists only suggests regeneration for a matching target and Project.
func deploymentWorkflowExists(path string) error {
	return fmt.Errorf("%s already exists. Keep other targets in separate files under .github/workflows. To regenerate this same deployment, move its workflow aside first.\n  mv -i %s %s\nThen rerun the same forj deploy:ci command and reapply your customizations before committing", path, clioutput.ShellQuote(filepath.ToSlash(path)), clioutput.ShellQuote(filepath.Base(path)+".backup"))
}

// deploymentWorkflowTargetPath reserves the original workflow filename for production.
func deploymentWorkflowTargetPath(target string) string {
	if target == "" || target == "production" {
		return deploymentWorkflowPath
	}
	return ".github/workflows/forj-deploy-" + target + ".yml"
}

// deploymentWorkflowProjectKey maps common paths such as services/shop to
// services.shop. A digest avoids collisions when a path needs escaping or
// shortening, including on case-insensitive filesystems and Actions queues.
func deploymentWorkflowProjectKey(project string) string {
	project = filepath.ToSlash(filepath.Clean(project))
	if len(project) <= 80 && strings.Trim(project, "abcdefghijklmnopqrstuvwxyz0123456789-_/") == "" {
		return strings.ReplaceAll(project, "/", ".")
	}
	digest := sha256.Sum256([]byte(project))
	return fmt.Sprintf("project+%x", digest[:8])
}

// deploymentWorkflowLocation keeps Actions files at the Git worktree root and deployment in the Project.
func deploymentWorkflowLocation(ctx context.Context, target string) (string, string, error) {
	workflow := filepath.FromSlash(deploymentWorkflowTargetPath(target))
	prefix, err := deploymentGitPrefix(ctx)
	if err != nil || prefix == "" {
		// Projects can generate workflows before Git is initialized or installed.
		return workflow, "", nil
	}
	project := strings.TrimSuffix(prefix, "/")
	if !filepath.IsLocal(project) || strings.ContainsAny(project, "$`\r\n") {
		return "", "", errors.New("Project path must be inside the Git worktree and contain no Actions expressions or shell substitutions")
	}
	if target == "" {
		target = "production"
	}
	workflow = filepath.FromSlash(".github/workflows/forj-deploy." + deploymentWorkflowProjectKey(project) + "." + target + ".yml")
	path, err := filepath.Rel(filepath.FromSlash(project), workflow)
	return path, project, err
}

// checkWorkflow refuses duplicate deployments even when their files have been
// renamed or a build gate changed since the workflow was first generated.
func (c CICmd) checkWorkflow(path, project string) error {
	workflows, err := localWorkflows(path)
	if err != nil {
		return err
	}
	for _, workflow := range workflows {
		if workflow.deploys(project, c.Target) {
			return deploymentWorkflowExists(workflow.path)
		}
	}
	if _, err := os.Lstat(path); err == nil {
		return occupiedWorkflowPath(path)
	} else if !os.IsNotExist(err) {
		return err
	}
	if c.On != "success" {
		return nil
	}
	matched, example, err := workflows.push(c.Branch, c.Workflow)
	if err != nil || matched {
		return err
	}
	suffix := ""
	if c.Target != "" {
		suffix += " --target " + clioutput.ShellQuote(c.Target)
	}
	if c.Branch != "main" {
		suffix += " --branch " + clioutput.ShellQuote(c.Branch)
	}
	hint := "Add a push build workflow with that name first."
	if example != "" {
		hint = "To use the existing build, run\n  forj deploy:ci --workflow " + example + suffix
	}
	return fmt.Errorf("no workflow named %q in %s listens for pushes to %q. %s\nTo deploy on every push without waiting for a build, run\n  forj deploy:ci --on push%s", c.Workflow, filepath.Dir(path), c.Branch, hint, suffix)
}

// localWorkflow reads only the trigger and deployment steps needed to help
// the operator. GitHub's environment label can be renamed or have a URL.
type localWorkflow struct {
	path string
	Name string
	On   any
	Jobs map[string]struct {
		Steps []struct {
			ID        string `yaml:"id"`
			Directory string `yaml:"working-directory"`
		}
	}
}

// deploys uses the generated step identity across shell and environment edits.
// An empty target matches any generated deployment, including other Projects.
func (w localWorkflow) deploys(project, target string) bool {
	for _, job := range w.Jobs {
		for _, step := range job.Steps {
			actual, ok := strings.CutPrefix(step.ID, "forj_deploy_")
			if ok && actual != "" && (target == "" || actual == target && filepath.Clean(step.Directory) == filepath.Clean(project)) {
				return true
			}
		}
	}
	return false
}

// workflowCatalog keeps duplicate detection and build suggestions on one
// snapshot, even in repositories with a workflow per target.
type workflowCatalog []localWorkflow

// localWorkflows indexes regular YAML files beside the deployment workflow.
func localWorkflows(path string) (workflowCatalog, error) {
	dir := filepath.Dir(path)
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	var workflows workflowCatalog
	for _, entry := range entries {
		file := filepath.Join(dir, entry.Name())
		ext := filepath.Ext(file)
		if !entry.Type().IsRegular() || (ext != ".yaml" && ext != ".yml") {
			continue
		}
		body, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		workflow := localWorkflow{path: file}
		if yaml.Unmarshal(body, &workflow) == nil {
			workflows = append(workflows, workflow)
		}
	}
	return workflows, nil
}

// discoverPushWorkflow gives the listener the same build gate advice as deploy:ci.
func discoverPushWorkflow(path, branch, name string) (bool, string, error) {
	workflows, err := localWorkflows(path)
	if err != nil {
		return false, "", err
	}
	return workflows.push(branch, name)
}

// push excludes generated deployments from the list of candidate builds.
func (workflows workflowCatalog) push(branch, name string) (bool, string, error) {
	var example string
	for _, workflow := range workflows {
		if workflow.deploys("", "") {
			continue
		}
		matched, err := workflowPush(workflow.On, branch)
		if err != nil {
			if workflow.Name == name {
				return false, "", fmt.Errorf("inspect %s: %w", workflow.path, err)
			}
			continue
		}
		if !matched {
			continue
		}
		if workflow.Name == name {
			return true, "", nil
		}
		if name := workflow.Name; strings.TrimSpace(name) != "" && !strings.ContainsAny(name, "\r\n") && !strings.Contains(name, "${{") {
			example = clioutput.ShellQuote(name)
		}
	}
	return false, example, nil
}

// workflowPush checks branch eligibility before recommending a local build gate.
func workflowPush(on any, branch string) (bool, error) {
	switch events := on.(type) {
	case string:
		return events == "push", nil
	case []any:
		return slices.Contains(events, any("push")), nil
	case map[string]any:
		push, ok := events["push"]
		if !ok || push == nil {
			return ok, nil
		}
		filters, ok := push.(map[string]any)
		if !ok {
			return false, nil
		}
		branches, include := filters["branches"]
		ignored, exclude := filters["branches-ignore"]
		if include && exclude {
			return false, errors.New("push cannot define both branches and branches-ignore")
		}
		if include {
			return workflowBranchFilter(branches, branch, false)
		}
		if exclude {
			return workflowBranchFilter(ignored, branch, true)
		}
		return filters["tags"] == nil && filters["tags-ignore"] == nil, nil
	}
	return false, nil
}

// workflow binds checkout and deployment to the same revision, excluding builds from pull requests.
func (c *CICmd) workflow(project string) ([]byte, error) {
	target := c.Target
	if target == "" {
		target = "production"
	}
	if err := targets.ValidateName(target); err != nil {
		return nil, err
	}
	trigger := map[string]any{}
	revision := "${{ github.sha }}"
	condition := ""
	if c.On != "release" && (strings.TrimSpace(c.Branch) == "" || strings.ContainsAny(c.Branch, "*?[]!+\\\r\n") || strings.Contains(c.Branch, "${{")) {
		return nil, errors.New("--branch requires one literal branch")
	}
	switch c.On {
	case "push":
		trigger["push"] = map[string]any{"branches": []string{c.Branch}}
	case "success":
		if strings.TrimSpace(c.Workflow) == "" || strings.Contains(c.Workflow, "${{") {
			return nil, errors.New("--workflow requires a literal workflow name")
		}
		trigger["workflow_run"] = map[string]any{"workflows": []string{c.Workflow}, "types": []string{"completed"}, "branches": []string{c.Branch}}
		revision = "${{ github.event.workflow_run.head_sha }}"
		condition = "github.event.workflow_run.conclusion == 'success' && github.event.workflow_run.event == 'push' && github.event.workflow_run.head_repository.full_name == github.repository"
	case "release":
		trigger["release"] = map[string]any{"types": []string{"published"}}
	default:
		return nil, fmt.Errorf("unsupported deployment trigger %q", c.On)
	}
	// An older successful build must fail the revision check if the branch has advanced.
	checkout := "refs/heads/" + c.Branch
	if c.On == "release" {
		checkout = revision
	}
	deploy := map[string]any{
		"id":   "forj_deploy_" + target,
		"name": "Deploy " + target, "shell": "bash", "run": strings.Replace(deploymentWorkflowScript, "--target production", "--target "+target, 1),
		"env": map[string]string{
			"FORJ_REVISION": revision,
			"FORJ_HOST":     "${{ vars.FORJ_HOST }}",
			"FORJ_DOMAIN":   "${{ vars.FORJ_DOMAIN }}",
			"FORJ_INGRESS":  "${{ vars.FORJ_INGRESS }}",
			"FORJ_PUBLISH":  "${{ vars.FORJ_PUBLISH }}",
		},
	}
	if project != "" {
		deploy["working-directory"] = project
	}
	name := "Deploy " + target
	group := "forj-" + target
	if project != "" {
		name += " (" + project + ")"
		group = "forj-" + deploymentWorkflowProjectKey(project) + "." + target
	}
	job := map[string]any{
		"environment": target,
		"runs-on":     []string{"self-hosted", "forj-deploy"},
		"concurrency": map[string]any{"group": group, "queue": "max", "cancel-in-progress": false},
		"steps": []any{
			map[string]any{"uses": "actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1", "with": map[string]any{
				"ref": checkout, "persist-credentials": false, "submodules": "recursive",
			}},
			deploy,
		},
	}
	if condition != "" {
		job["if"] = condition
	}
	return yaml.Marshal(map[string]any{
		"name": name, "on": trigger, "permissions": map[string]string{"contents": "read"},
		"jobs": map[string]any{"deploy": job},
	})
}

const deploymentWorkflowScript = `set -eu
: "${FORJ_REVISION:?Missing revision}"
args=(--target production --revision "$FORJ_REVISION" --no-interaction --json)
if [ -n "${FORJ_HOST:-}" ]; then args+=(--host "$FORJ_HOST"); fi
if [ -n "${FORJ_DOMAIN:-}" ]; then args+=(--domain "$FORJ_DOMAIN"); fi
if [ -n "${FORJ_INGRESS:-}" ]; then args+=("--ingress=$FORJ_INGRESS"); fi
if [ -n "${FORJ_PUBLISH:-}" ]; then args+=("--publish=$FORJ_PUBLISH"); fi
forj deploy "${args[@]}"
`
