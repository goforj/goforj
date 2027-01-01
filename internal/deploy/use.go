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
	cmd.Name("use").Group("deploy").Summary("List targets or select where runtime commands run")
	cmd.Arg(&c.Target).Optional().Help("Shared target, custom Compose binding, or local")
	cmd.Description(`Usage
  forj use                    List targets and show the active selection
  forj use production         Verify and select production for this checkout
  forj ps                     Inspect the selected services
  forj deploy:status          Check the selected release
  forj use local              Return to local development

Run once without switching
  forj use staging about                  Run an App command
  forj use staging logs -f                Follow service logs
  forj use staging deploy:status          Check the release
  forj use staging deploy --dry-run       Preview a source deployment

Your selection persists across terminals for this checkout. It applies to
App commands, service operations and managed releases. Development commands
such as build, dev and make:controller stay local. With local selected,
forj deploy still uses the only target in deploy.yaml.

CI ignores personal selections. Name the target for each operation.
  forj use staging --no-interaction restart
  forj deploy --target staging --no-interaction`)
}

// Run records a choice only after a successful connection. Clearing a stale
// choice must remain possible when the host or deploy.yaml is unavailable.
func (c *UseCmd) Run(ctx context.Context) error {
	if c.Target == "" {
		return listTargets(os.Stdout)
	}
	if os.Getenv("CI") != "" {
		return errors.New("CI cannot change personal selections. Name the target on each command, for example forj use NAME ps")
	}
	bundle, err := standaloneBinding(nil)
	if err != nil {
		return err
	}
	if bundle != nil {
		return fmt.Errorf("runtime commands here use the deployment bundle for %s. Run forj --help here or select a target outside the bundle", bundle.Project)
	}
	if c.Target == "local" {
		return clearTarget()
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
		if err := requireDeploymentProject(); err != nil {
			return err
		}
		d, err := configuredDestination(cfg, c.Target, targets.Selection{}, existingTarget)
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

// clearTarget allows an operator to forget a stale or unreadable selection
// even after a branch removes its binding. An empty subdirectory is still a mistake.
func clearTarget() error {
	if err := requireDeploymentProject(); err != nil {
		current, readErr := targets.Active()
		bindings, _ := targetNames(targets.Config{})
		if readErr == nil && current.Name == "" && len(bindings) == 0 {
			return err
		}
	}
	if err := targets.Select(targets.Selection{}); err != nil {
		return err
	}
	fmt.Println("Using local development for this checkout.")
	if name := LocalDeployDefault(); name != "" {
		fmt.Printf("forj deploy still targets %s.\n", name)
	}
	return nil
}

// LocalDeployDefault names the only shared destination without blocking local work on a damaged deploy.yaml.
func LocalDeployDefault() string {
	if requireDeploymentProject() != nil {
		return ""
	}
	cfg, err := targets.Load()
	if err != nil {
		return ""
	}
	return cfg.OnlyTarget()
}

// SelectionStatus gives help the same offline destination check as the target list.
// Return the stored name alongside the error so the operator can identify the stale choice.
func SelectionStatus() (targets.Selection, error) {
	selected, err := activeTarget("")
	if err != nil || selected.Name == "" {
		return selected, err
	}
	cfg, err := targets.Load()
	if err != nil {
		return selected, err
	}
	_, _, err = targetSummary(cfg, selected.Name, selected)
	return selected, err
}

// listTargets needs no daemon or production credentials, even for broken bindings.
func listTargets(w io.Writer) error {
	bundle, err := standaloneBinding(nil)
	if err != nil {
		return err
	}
	if bundle != nil {
		fmt.Fprintf(w, "Deployment bundle · %s · %s\nRun forj ps to inspect services or forj --help for available commands.\n", bundle.Project, targetLabel(bundle.Host))
		return nil
	}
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
	if len(names) == 0 && active.Name == "" {
		if err := requireDeploymentProject(); err != nil {
			return err
		}
	}
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "  TARGET\tDESTINATION\tCONFIGURED DOMAIN")
	ci := os.Getenv("CI") != ""
	if !ci {
		marker := " "
		if active.Name == "" {
			marker = "*"
		}
		fmt.Fprintf(table, "%s local\tThis checkout\t\n", marker)
	}
	var changed bool
	for _, name := range names {
		label, domain, err := targetSummary(cfg, name, active)
		marker := " "
		if active.Name == name {
			marker = "*"
			if err != nil {
				marker = "!"
				label += " (selection changed)"
				changed = true
			}
		}
		fmt.Fprintf(table, "%s %s\t%s\t%s\n", marker, name, label, domain)
	}
	if err := table.Flush(); err != nil {
		return err
	}
	if active.Name != "" && !slices.Contains(names, active.Name) {
		return fmt.Errorf("selected target %q is missing. Run forj use local or choose another target", active.Name)
	}
	switch {
	case changed:
		fmt.Fprintf(w, "\nReview the destination, then run forj use %s again or return with forj use local.\n", active.Name)
	case ci:
		fmt.Fprintln(w, "\nCI ignores personal selections. Use forj use NAME COMMAND or forj deploy --target NAME --dry-run.")
	case len(names) == 0:
		fmt.Fprintln(w, "\nRun forj deploy to create the first deployment.")
	case active.Name == "":
		fmt.Fprintln(w, "\nSelect with forj use NAME or inspect once with forj use NAME ps.")
		if name := cfg.OnlyTarget(); name != "" {
			fmt.Fprintf(w, "forj deploy targets %s.\n", name)
		}
	default:
		fmt.Fprintln(w, "\nInspect with forj ps or switch back with forj use local.")
	}
	return nil
}

// targetSummary uses the same offline checks as dispatch before showing a
// changed host or Compose project as the operator's verified destination.
func targetSummary(cfg targets.Config, name string, active targets.Selection) (label, domain string, err error) {
	if t, ok := cfg.Targets[name]; ok {
		if name == active.Name {
			if _, err := configuredDestination(cfg, name, active, existingTarget); err != nil {
				return "Check deploy.yaml and .goforj.yml", "", err
			}
		}
		return (destination{shared: t}).label(), t.Domain, nil
	}
	d, err := customTarget(name, nil)
	if err != nil {
		return "Check deploy/" + name + ".yml", "", err
	}
	ctx := context.Background()
	if active.Name == name {
		ctx, err = d.selectionContext(ctx, active)
		if err != nil {
			return "Check deploy/" + name + ".yml", "", err
		}
	}
	return deploymentDockerChoice(ctx, d.Host), d.Domain, nil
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
	names := slices.Collect(maps.Keys(cfg.Targets))
	entries, err := os.ReadDir("deploy")
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".yml")
		_, shared := cfg.Targets[name]
		if ok && !shared && entry.Type().IsRegular() && targets.ValidateName(name) == nil {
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
	binding, err := loadDeployment(filepath.Join("deploy", name+".yml"))
	if err != nil {
		return nil, err
	}
	if binding == nil {
		return nil, missingTarget(name)
	}
	if binding.generated {
		return nil, fmt.Errorf("deploy/%s.yml is generated. Configure %s in deploy.yaml to use the host release", name, name)
	}
	return &selectedDeployment{
		composeDeployment: *binding, mode: customDeployment,
		target: name, prefix: runtimePrefix(name), args: args,
	}, nil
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
	if err := requireDeploymentProject(); err != nil {
		return err
	}
	return firstDeploymentHint(name)
}

// firstDeploymentHint keeps a missing destination on an offline preview path.
func firstDeploymentHint(name string) error {
	return fmt.Errorf("no target %q in deploy.yaml. Preview a first deployment with forj deploy --target %s --host USER@HOST --dry-run", name, name)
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

// approve names the source operation so a refusal gives the correct automation syntax.
func (h *hostDeployment) approve(op, explicit string, unattended bool, reason string) error {
	return approveOperation(h.name, h.project, h.label(), explicit != "", unattended, reason, deploymentCommand(h.name, op)+" --no-interaction")
}

// approveOperation keeps destination cues on stderr so stdout remains machine-readable.
func approveOperation(name, project, host string, explicit, unattended bool, reason, hint string) error {
	fmt.Fprintf(os.Stderr, "[%s] %s · %s\n", name, strings.TrimSuffix(project, "-"+name), host)
	return confirmChange(project, reason, hint, explicit, unattended)
}

// confirmChange never treats redirected input, an implicit destination or an
// incomplete line as consent.
func confirmChange(project, reason, hint string, explicit, unattended bool) error {
	if reason == "" || explicit && unattended {
		return nil
	}
	if unattended || !deploymentTerminal() {
		return fmt.Errorf("%s. Confirmation required for %s. For automation use %s", reason, project, hint)
	}
	fmt.Fprintf(os.Stderr, "%s.\nType %s to continue: ", reason, project)
	return confirmProject(os.Stdin, project)
}

// confirmProject requires the complete Compose project name on one input line.
func confirmProject(reader io.Reader, project string) error {
	line, err := bufio.NewReader(reader).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != project {
		return errors.New("canceled. No changes made")
	}
	return nil
}
