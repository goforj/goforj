package deploy

import (
	"context"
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

Review and commit ` + deploymentWorkflowPath + `.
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
	path, project, err := deploymentWorkflowLocation(ctx)
	if err != nil {
		return err
	}
	c.Target = destination.name
	data, err := c.workflow(project)
	if err != nil {
		return err
	}
	if c.On == "success" {
		if err := c.checkWorkflow(path); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("%s already exists. To regenerate, move it aside first.\n  mv -i %s forj-deploy.yml.backup\nThen rerun the same forj deploy:ci command and reapply your customizations before committing", path, clioutput.ShellQuote(filepath.ToSlash(path)))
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

// deploymentWorkflowLocation keeps Actions files at the Git worktree root and deployment in the Project.
func deploymentWorkflowLocation(ctx context.Context) (string, string, error) {
	prefix, err := deploymentGitPrefix(ctx)
	if err != nil || prefix == "" {
		// Projects can generate workflows before Git is initialized or installed.
		return filepath.FromSlash(deploymentWorkflowPath), "", nil
	}
	project := strings.TrimSuffix(prefix, "/")
	if !filepath.IsLocal(project) || strings.ContainsAny(project, "$`\r\n") {
		return "", "", errors.New("Project path must be inside the Git worktree and contain no Actions expressions or shell substitutions")
	}
	path, err := filepath.Rel(filepath.FromSlash(project), filepath.FromSlash(deploymentWorkflowPath))
	return path, project, err
}

// checkWorkflow catches a missing build gate before creating a file that would never run.
func (c CICmd) checkWorkflow(path string) error {
	if _, err := os.Lstat(path); err == nil {
		// Let the exclusive create report the existing file, even on a changed trigger.
		return nil
	}
	matched, example, err := discoverPushWorkflow(path, c.Branch, c.Workflow)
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

// discoverPushWorkflow shares local build discovery between CI generation and listener setup.
func discoverPushWorkflow(path, branch, name string) (bool, string, error) {
	dir := filepath.Dir(path)
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return false, "", err
	}
	var example string
	for _, entry := range entries {
		if filepath.Join(dir, entry.Name()) == path {
			continue
		}
		ext := filepath.Ext(entry.Name())
		if !entry.Type().IsRegular() || (ext != ".yaml" && ext != ".yml") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			return false, "", err
		}
		var workflow struct {
			Name string
			On   any
		}
		if yaml.Unmarshal(data, &workflow) != nil {
			continue
		}
		matched, err := workflowPush(workflow.On, branch)
		if err != nil {
			if workflow.Name == name {
				return false, "", fmt.Errorf("inspect %s: %w", path, err)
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
	job := map[string]any{
		"environment": target,
		"runs-on":     []string{"self-hosted", "forj-deploy"},
		"concurrency": map[string]any{"group": "forj-" + target, "queue": "max", "cancel-in-progress": false},
		"steps": []any{
			map[string]any{"uses": "actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1", "with": map[string]any{"ref": checkout, "persist-credentials": false}},
			deploy,
		},
	}
	if condition != "" {
		job["if"] = condition
	}
	return yaml.Marshal(map[string]any{
		"name": "Deploy " + target, "on": trigger, "permissions": map[string]string{"contents": "read"},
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
