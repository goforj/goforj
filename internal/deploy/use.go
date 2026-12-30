package deploy

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"

	"goforj.dev/command"
	"goforj.dev/internal/compose"
	"goforj.dev/internal/deploy/targets"
)

// UseCmd changes the runtime destination for this user and checkout.
type UseCmd struct{ Target string }

// Define teaches the lifetime of a selection before an operator can make one.
func (c *UseCmd) Define(cmd *command.Command) {
	cmd.Name("use").Summary("List targets or select where runtime commands run")
	cmd.Arg(&c.Target).Optional().Help("Target from deploy.yaml, or local")
	cmd.Description(`Usage
  forj use                    List targets and show the active selection
  forj use production         Verify and select production for this checkout
  forj ps                     Inspect the selected services
  forj use staging about      Run once without changing the selection
  forj use local              Return to local development

The selection persists across terminals for this user and Project checkout.
Runtime commands such as about, ps, logs and down use that target.
Development commands such as build, dev and make:controller stay local.
CI ignores personal selections. For unattended changes, specify the target
and opt in explicitly, for example forj use staging --no-interaction restart.`)
}

// Run records a choice only after a successful connection. Clearing a stale
// choice must remain possible when the host or deploy.yaml is unavailable.
func (c *UseCmd) Run(ctx context.Context) error {
	if c.Target == "" {
		return listTargets(os.Stdout)
	}
	if err := requireDeploymentProject(); err != nil {
		return err
	}
	if c.Target == "local" {
		if err := targets.Select(targets.Selection{}); err != nil {
			return err
		}
		fmt.Println("Using local development for this checkout.")
		return nil
	}
	if os.Getenv("CI") != "" {
		return fmt.Errorf("CI ignores personal selections. Run forj use %s COMMAND or forj deploy --target %s", c.Target, c.Target)
	}
	if err := targets.ValidateName(c.Target); err != nil {
		return err
	}
	cfg, err := targets.Load()
	if err != nil {
		return err
	}
	var choice targets.Selection
	var label string
	if _, ok := cfg.Targets[c.Target]; ok {
		d, err := configuredDestination(cfg, c.Target, targets.Selection{}, false)
		if err != nil {
			return err
		}
		_, h, err := d.open(ctx)
		if err != nil {
			return err
		}
		choice = targets.Selection{Name: c.Target, Project: h.project, Host: h.shared.Host, Context: h.shared.Context, Daemon: h.engine.id}
		label = h.label()
	} else {
		d, err := customTarget(c.Target, nil)
		if err != nil {
			return err
		}
		ctx, err = pinDockerContext(ctx, d.Host)
		if err != nil {
			return err
		}
		id, _, err := deploymentDockerInfo(ctx, d.Host, "{{.ID}}")
		if err != nil {
			return err
		}
		choice = targets.Selection{Name: c.Target, Project: d.Project, Binding: c.Target + ".yml", Host: d.Host, Daemon: id}
		if choice.Host == "" {
			choice.Context = compose.DockerContext(ctx)
			if choice.Context == "" {
				choice.Context = os.Getenv("DOCKER_CONTEXT")
			}
			if choice.Context == "" {
				choice.Host = os.Getenv("DOCKER_HOST")
			}
		}
		label = deploymentDockerChoice(ctx, d.Host)
	}
	if err := targets.Select(choice); err != nil {
		return err
	}
	fmt.Printf("Using %s · %s for this checkout. Run forj use local to switch back.\n", choice.Name, label)
	return nil
}

// listTargets needs no daemon or production credentials, even for broken bindings.
func listTargets(w io.Writer) error {
	cfg, err := targets.Load()
	if err != nil {
		return err
	}
	active, err := activeTarget("")
	if err != nil {
		return err
	}
	names, err := targetNames(cfg)
	if err != nil {
		return err
	}
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "  TARGET\tDESTINATION\tDOMAIN")
	mark := func(name string) string {
		if name == active.Name {
			return "* "
		}
		return "  "
	}
	fmt.Fprintf(table, "%slocal\tThis checkout\t\n", mark(""))
	for _, name := range names {
		if t, ok := cfg.Targets[name]; ok {
			fmt.Fprintf(table, "%s%s\t%s\t%s\n", mark(name), name, (destination{shared: t}).label(), t.Domain)
			continue
		}
		d, err := customTarget(name, nil)
		if err != nil {
			fmt.Fprintf(table, "%s%s\tCheck deploy/%s.yml\t\n", mark(name), name, name)
			continue
		}
		label := targetLabel(d.Host)
		if active.Name == name {
			ctx, err := d.selectionContext(context.Background(), active)
			if err != nil {
				label = "Check deploy/" + name + ".yml (selection changed)"
			} else {
				label = deploymentDockerChoice(ctx, d.Host)
			}
		}
		fmt.Fprintf(table, "%s%s\t%s\t%s\n", mark(name), name, label, d.Domain)
	}
	if err := table.Flush(); err != nil {
		return err
	}
	if active.Name != "" && !slices.Contains(names, active.Name) {
		return fmt.Errorf("selected target %q is missing. Run forj use local or choose another target", active.Name)
	}
	if len(names) == 0 {
		fmt.Fprintln(w, "\nRun forj deploy to create the first deployment.")
	}
	return nil
}

// loadTargetNames supports completion and diagnostics without opening a Docker connection.
func loadTargetNames() ([]string, error) {
	cfg, err := targets.Load()
	if err != nil {
		return nil, err
	}
	return targetNames(cfg)
}

// targetNames merges hand-written Compose bindings and shared managed targets
// without making shell completion connect to Docker.
func targetNames(cfg targets.Config) ([]string, error) {
	names := slices.Sorted(maps.Keys(cfg.Targets))
	entries, err := os.ReadDir("deploy")
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".yml")
		if ok && entry.Type().IsRegular() && targets.ValidateName(name) == nil && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names, nil
}

// customTarget keeps operator-owned Compose bindings independent of GoForj releases.
func customTarget(name string, args []string) (*selectedDeployment, error) {
	if err := targets.ValidateName(name); err != nil {
		return nil, err
	}
	d, err := loadDeployment(filepath.Join("deploy", name+".yml"), "forj use "+name, args)
	if err != nil {
		return nil, err
	}
	if d == nil {
		return nil, missingTarget(name)
	}
	if d.generated {
		return nil, fmt.Errorf("deploy/%s.yml is generated. Configure %s in deploy.yaml to use the host release", name, name)
	}
	d.target = name
	return d, nil
}

// missingTarget never suggests an implicit deploy, which could select another host.
func missingTarget(name string) error {
	if _, err := os.Stat("forj.deploy.yml"); err == nil {
		return fmt.Errorf("no target %q in this bundle. Run forj --help here", name)
	}
	names, err := loadTargetNames()
	if err != nil {
		return err
	}
	if len(names) > 0 {
		return fmt.Errorf("no target %q in this checkout. Available targets: %s", name, strings.Join(names, ", "))
	}
	return fmt.Errorf("no target %q in this checkout. Preview a first deployment with forj deploy --target %s --host USER@HOST --dry-run", name, name)
}

// selectionContext prevents edits and ambient Docker settings from redirecting a verified custom target.
func (d selectedDeployment) selectionContext(ctx context.Context, choice targets.Selection) (context.Context, error) {
	if choice.Binding == "" || d.Project != choice.Project {
		return nil, fmt.Errorf("the Compose project for %s changed. Review the binding and run forj use %s again", choice.Name, choice.Name)
	}
	if choice.Context != "" {
		if d.Host != "" {
			return nil, errors.New("deployment transport changed. Verify it with forj use")
		}
		return compose.WithDockerContext(ctx, choice.Context), nil
	}
	if choice.Host != d.Host && !(d.Host == "" && choice.Host == os.Getenv("DOCKER_HOST") && os.Getenv("DOCKER_CONTEXT") == "") {
		return nil, errors.New("deployment destination changed. Verify it with forj use")
	}
	return ctx, nil
}

// operationFlagsForTarget requires automation to name the destination of a write.
func operationFlagsForTarget(cmd *command.Command, name *string, unattended *bool) {
	cmd.Flag(name).Name("target").Help("Deployment target in deploy.yaml")
	cmd.Flag(unattended).Name("no-interaction").Help("Confirm the operation for the explicit --target without prompting")
}

// approve names the destination on stderr, keeping stdout usable by pipelines.
func (h *hostDeployment) approve(explicit string, unattended bool, reason string) error {
	return approveOperation(h.name, h.project, h.label(), explicit != "", unattended, reason)
}

// approveOperation never treats EOF, redirected input or an implicit selection
// as consent. Scripts must name the target and request unattended operation.
func approveOperation(name, project, host string, explicit, unattended bool, reason string) error {
	fmt.Fprintf(os.Stderr, "[%s] %s · %s\n", name, strings.TrimSuffix(project, "-"+name), host)
	if reason == "" {
		return nil
	}
	if unattended && explicit {
		return nil
	}
	if !deploymentTerminal() || unattended {
		return fmt.Errorf("%s. Confirmation required for %s. For automation specify the target and --no-interaction", reason, project)
	}
	fmt.Fprintf(os.Stderr, "%s.\nType %s to continue: ", reason, project)
	if err := confirmProject(os.Stdin, project); err != nil {
		return err
	}
	return nil
}

// confirmProject requires the complete Compose project name on one input line.
func confirmProject(reader io.Reader, project string) error {
	line, err := bufio.NewReader(reader).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != project {
		return errors.New("canceled. No changes made")
	}
	return nil
}
