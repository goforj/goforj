package deploy

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"goforj.dev/internal/compose"
	"goforj.dev/internal/deploy/targets"
	"goforj.dev/project"
)

// destination links a shared target to a specific Project. Only an operator's
// selection includes a daemon pin. The repository never stores a personal choice.
type destination struct {
	name       string
	project    string
	module     string
	shared     targets.Target
	selected   targets.Selection
	configured bool
}

var deploymentSeparators = regexp.MustCompile("[^a-z0-9]+")

// composeProject keeps four inputs consistent: the lock, volume, route and Compose stack.
func composeProject(projectName, target string) (string, error) {
	if err := targets.ValidateName(target); err != nil {
		return "", err
	}
	name := strings.Trim(deploymentSeparators.ReplaceAllString(strings.ToLower(projectName), "-"), "-")
	if name == "" {
		return "", errors.New("use a Project name with at least one letter or digit")
	}
	if name[0] < 'a' || name[0] > 'z' {
		name = "app-" + name
	}
	name += "-" + target
	if len(name) > 128 {
		return "", fmt.Errorf("deployment name %q exceeds the 128-character limit", name)
	}
	return name, nil
}

// activeTarget keeps the daemon pin for the selected target, including when
// named explicitly. CI and one-off commands for other targets use their own destination.
func activeTarget(requested string) (targets.Selection, error) {
	if os.Getenv("CI") != "" {
		return targets.Selection{}, nil
	}
	selected, err := targets.Active()
	if requested != "" && requested != selected.Name {
		return targets.Selection{}, err
	}
	return selected, err
}

// deploymentCommand keeps recovery on the inspected target even when another target is selected.
func deploymentCommand(target, name string) string {
	cmd := "forj " + name
	if target != "" {
		cmd += " --target " + target
	}
	return cmd
}

// runtimePrefix keeps service commands on the target that produced the diagnostic.
func runtimePrefix(target string) string {
	if target == "" {
		return "forj"
	}
	return "forj use " + target
}

// targetPolicy controls when a command can name a destination absent from deploy.yaml.
type targetPolicy uint8

const (
	existingTarget targetPolicy = iota
	firstTargetAllowed
	newTargetAllowed
)

// resolveDestination reads the shared targets once so a concurrent edit cannot
// change the decision to bootstrap a new Project between two reads.
func resolveDestination(requested string, policy targetPolicy) (destination, error) {
	if err := requireDeploymentProject(); err != nil {
		return destination{}, err
	}
	config, err := targets.Load()
	if err != nil {
		return destination{}, err
	}
	selected, err := activeTarget(requested)
	if err != nil {
		return destination{}, err
	}
	if requested == "" {
		requested = selected.Name
	}
	return configuredDestination(config, requested, selected, policy)
}

// configuredDestination keeps the verified pin and shared settings from one
// lookup together. Only an intentional reselection gets a fresh connection.
func configuredDestination(config targets.Config, requested string, selected targets.Selection, policy targetPolicy) (destination, error) {
	implicit := requested == ""
	if requested == "" {
		switch len(config.Targets) {
		case 0:
			requested = "production"
		case 1:
			for name := range config.Targets {
				requested = name
			}
		default:
			return destination{}, fmt.Errorf("choose a deployment target with forj use NAME or pass --target NAME. Available targets: %s", strings.Join(slices.Sorted(maps.Keys(config.Targets)), ", "))
		}
	}
	if err := targets.ValidateName(requested); err != nil {
		return destination{}, err
	}
	shared, ok := config.Targets[requested]
	if !ok {
		if err := rejectCustomBinding(requested); err != nil {
			return destination{}, err
		}
		if selected.Name != "" {
			return destination{}, fmt.Errorf("no target %q in deploy.yaml. Check your branch or run forj use local to clear the selection", requested)
		}
		if policy != newTargetAllowed && len(config.Targets) > 0 {
			return destination{}, fmt.Errorf("no target %q in deploy.yaml. Available targets: %s", requested, strings.Join(slices.Sorted(maps.Keys(config.Targets)), ", "))
		}
		if policy == existingTarget {
			if implicit {
				return destination{}, errors.New("no targets in deploy.yaml. Preview the first deployment with forj deploy --dry-run")
			}
			return destination{}, firstDeploymentHint(requested)
		}
	}
	if selected.Name != "" && (selected.Host != shared.Host || selected.Context != shared.Context) {
		return destination{}, fmt.Errorf("the destination for %s changed. Review deploy.yaml and run forj use %s again", requested, requested)
	}
	cfg, err := project.LoadProjectConfig()
	if err != nil {
		return destination{}, err
	}
	name, err := composeProject(cfg.ProjectName, requested)
	if err != nil {
		return destination{}, err
	}
	if selected.Name != "" && (selected.Binding != "" || selected.Project != name) {
		return destination{}, fmt.Errorf("the Compose project for %s changed. Review the Project and run forj use %s again", requested, requested)
	}
	return destination{name: requested, project: name, module: cfg.GoModuleName, shared: shared, configured: ok, selected: selected}, nil
}

// rejectCustomBinding keeps managed recovery and previews from suggesting a
// Compose update when the operator only asked to inspect a custom target.
func rejectCustomBinding(name string) error {
	path := filepath.Join("deploy", name+".yml")
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	prefix := runtimePrefix(name)
	return fmt.Errorf("%s is a custom Compose binding. Run %s ps to inspect services or %s deploy --help for deployment options", path, prefix, prefix)
}

// transport fixes an explicit Docker context for the entire command, even
// when the operator has DOCKER_HOST pointing at a different development daemon.
func (d destination) transport(ctx context.Context) (context.Context, error) {
	if d.shared.Context != "" {
		return compose.WithDockerContext(ctx, d.shared.Context), nil
	}
	return pinDockerContext(ctx, d.shared.Host)
}

// label keeps remote operations visible without printing Docker credentials.
func (d destination) label() string {
	if d.shared.Context != "" {
		return fmt.Sprintf("Docker context %q", d.shared.Context)
	}
	return targetLabel(d.shared.Host)
}

// inspect checks a saved daemon pin before opening its volume or running commands.
func (d destination) inspect(ctx context.Context) (deploymentEngine, error) {
	engine, err := (&Cmd{Host: d.shared.Host}).inspectDocker(ctx)
	if err != nil {
		return engine, err
	}
	if d.selected.Daemon != "" && d.selected.Daemon != engine.id {
		return engine, fmt.Errorf("Docker daemon changed for %s on %s. Verify the host and run forj use %s again", d.name, d.label(), d.name)
	}
	return engine, nil
}

// target combines the published routing state with the selected connection.
// Host-side routing wins for operations on already-running services.
func (d destination) target(active deploymentRelease, withdrawn bool) deploymentTarget {
	t := deploymentTarget{Host: d.shared.Host, Project: d.project, Domain: active.Domain, Ingress: active.Ingress, Publish: active.Publish}
	if withdrawn {
		t.Domain = ""
	}
	return t
}

// configure validates explicit options before any host access. A login override
// may change the SSH username without redirecting a configured destination.
func (d *destination) configure(c *Cmd) error {
	if c.Provision && c.Host == "" {
		return errors.New("specify --host USER@HOST explicitly when using --provision")
	}
	if d.configured {
		if c.Host != "" {
			if d.shared.Host == "" || sshAddress(c.Host) != sshAddress(d.shared.Host) {
				return fmt.Errorf("--host conflicts with target %s in deploy.yaml. Choose a different target or correct the destination", d.name)
			}
			d.shared.Host = c.Host
		}
		c.Host = d.shared.Host
	} else {
		d.shared.Host = c.Host
	}
	return c.resolveTarget(deploymentTarget{})
}

// resolveRouting applies the shared defaults only after checking the host's
// withdrawal decisions. Explicit flags can restore each route independently.
func (d destination) resolveRouting(c *Cmd, record hostRecord) error {
	if c.Domain == "" && !record.Withdrawn && c.Ingress != "external" {
		c.Domain = d.shared.Domain
	}
	if c.Ingress == "" {
		c.Ingress = d.shared.Ingress
	}
	if len(c.Publish) == 0 {
		switch {
		case record.Pending != nil && record.Pending.WithdrawPorts:
			c.Publish = []string{"none"}
		// The host saves the entire port list. Reapplying checkout defaults
		// here could reopen just one protocol after a partial withdrawal.
		case !record.PortsWithdrawn && record.History.Active.Publish == "":
			c.Publish = slices.Clone(d.shared.Publish)
		}
	}
	return c.resolveTarget(d.target(record.History.Active, record.Withdrawn))
}

// sshAddress excludes the personal login from a stable SSH destination.
func sshAddress(host string) string {
	if _, addr, ok := strings.Cut(host, "@"); ok {
		return addr
	}
	return host
}

// remember saves a repeatable destination for a new target. A raw DOCKER_HOST
// can contain private endpoint details, so never write it into a shared file.
func (d *destination) remember(ctx context.Context, c Cmd) error {
	if d.configured || c.Revision != "" || os.Getenv("CI") != "" {
		return nil
	}
	t := targets.Target{Host: c.Host, Domain: c.Domain, Ingress: c.Ingress, Publish: slices.Clone(c.Publish)}
	if slices.Equal(t.Publish, []string{"none"}) {
		t.Publish = nil
	}
	if t.Ingress == "loopback" {
		t.Ingress = ""
	}
	if t.Host == "" {
		t.Context = compose.DockerContext(ctx)
		if t.Context == "" {
			t.Context = os.Getenv("DOCKER_CONTEXT")
		}
		if t.Context == "" {
			deploymentProgress.Infof("Using DOCKER_HOST for this deployment. Add a named Docker context or SSH host in deploy.yaml to share it.")
			return nil
		}
	}
	cfg, err := targets.Load()
	if err != nil {
		return err
	}
	if err := cfg.Save(d.name, t); err != nil {
		return fmt.Errorf("save target in deploy.yaml: %w", err)
	}
	d.configured = true
	deploymentProgress.Infof("Saved %s in deploy.yaml. Review it before sharing it with your team.", d.name)
	return nil
}
