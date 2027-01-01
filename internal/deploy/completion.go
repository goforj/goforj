package deploy

import (
	"maps"
	"os"
	"slices"
	"strings"

	"goforj.dev/internal/deploy/targets"
	"goforj.dev/internal/descriptor"
	"goforj.dev/internal/projectlayout"
	"goforj.dev/project"
)

// Completions only suggests names from disk. Tab must never start Docker or execute an App.
func Completions(args []string) ([]string, bool) {
	args = runtimeArgs(args)
	if len(args) == 1 && args[0] == "use" {
		names, _ := loadTargetNames()
		if os.Getenv("CI") == "" {
			names = append(names, "local")
		}
		return append(names, "--help"), true
	}
	explicit := len(args) > 1 && args[0] == "use"
	if !explicit {
		d, err := standaloneBinding(args)
		if err != nil {
			return nil, true
		}
		if d != nil {
			if d.mode == portableDeployment {
				if len(args) == 0 {
					return append(d.completions(), "--confirm"), true
				}
				if len(args) == 1 && args[0] == "--confirm" {
					return []string{d.Project}, true
				}
				if err := d.bundleConfirmation(); err != nil {
					return nil, true
				}
			}
			return d.completions(), true
		}
		if len(args) == 0 || !runtimeCommand(args) {
			return nil, false
		}
	}
	var name string
	if explicit {
		name, args = args[1], runtimeArgs(args[2:])
	} else {
		selection, err := activeTarget("")
		if err != nil || selection.Name == "" {
			return nil, err != nil
		}
		name = selection.Name
	}
	cfg, err := targets.Load()
	if err != nil {
		return nil, true
	}
	unattended := len(args) > 0 && args[0] == "--no-interaction"
	if unattended {
		args = args[1:]
	}
	var names []string
	if _, managed := cfg.Targets[name]; managed {
		if !explicit && (len(args) == 0 || !isDeploymentOperation(args[0]) && args[0] != "--") {
			return nil, false
		}
		d := destination{name: name}.managedCommand(args, explicit, unattended)
		names = d.completions()
		if explicit && (len(args) == 0 || len(args) == 1 && args[0] == "help") {
			names = append(names, releaseCommands...)
		}
	} else {
		d, err := customTarget(name, args)
		if err != nil {
			return nil, explicit
		}
		if !explicit {
			d.prefix = "forj"
		}
		names = d.completions()
	}
	if explicit && len(args) == 0 && !unattended {
		names = append(names, "--no-interaction")
	}
	return names, true
}

// completionApps uses the checkout only for suggestions. Execution still resolves
// managed Apps from the host release, which may differ from this branch.
func (d selectedDeployment) completionApps() []string {
	if d.mode != managedDeployment {
		return slices.Sorted(maps.Keys(d.Apps))
	}
	return managedServiceNames(false)
}

// managedServiceNames mirrors generated App names for offline completion.
// Migration containers belong in log queries only, never in lifecycle hints.
func managedServiceNames(includeMigrations bool) []string {
	cfg, err := project.LoadProjectConfig()
	if err != nil {
		return nil
	}
	var names []string
	for _, app := range projectlayout.RuntimeApps(".", cfg) {
		components := descriptor.AppComponents(cfg, app.Name)
		if !components.HasRuntime() {
			continue
		}
		names = append(names, app.Name)
		if includeMigrations && components.HasDatabase() {
			names = append(names, "migrate_"+app.Name)
		}
	}
	return names
}

// completions respects the explicit App selector when names collide with service controls.
func (d selectedDeployment) completions() []string {
	args := d.args
	if len(args) > 0 && isDeploymentOperation(args[0]) {
		return d.operationCompletions(args)
	}
	if len(args) > 0 && args[0] == "--" {
		if len(args) == 1 {
			return d.completionApps()
		}
		if len(args) == 2 && slices.Contains(d.completionApps(), args[1]) {
			return []string{"--help", "about"}
		}
		return nil
	}
	if len(args) > 0 && (args[0] != "help" || len(args) > 1) {
		if len(args) == 1 && !reservedAppName(d.prefix, args[0]) && slices.Contains(d.completionApps(), args[0]) {
			return []string{"--help", "about"}
		}
		return nil
	}
	names := []string{"--help"}
	for _, op := range deploymentOperations {
		if op.name != "deploy" || d.mode != managedDeployment {
			names = append(names, op.name)
		}
	}
	apps := d.completionApps()
	escaped := false
	for _, name := range apps {
		if reservedAppName(d.prefix, name) {
			escaped = true
		} else {
			names = append(names, name)
		}
	}
	if len(args) == 0 {
		names = append(names, "help")
		if escaped {
			names = append(names, "--")
		}
		if slices.Contains(apps, project.DefaultAppName) && !slices.Contains(apps, "about") {
			names = append(names, "about")
		}
	}
	return names
}

// operationCompletions suggests services and flags without contacting the selected host.
func (d selectedDeployment) operationCompletions(args []string) []string {
	if args[0] == "deploy" {
		if len(args) != 1 {
			return nil
		}
		options := []string{"--help"}
		if d.mode == portableDeployment {
			options = append(options, "--publish=none")
		}
		return options
	}
	if err := d.validateOperation(args); err != nil {
		return nil
	}
	op, _ := operationPolicy(args[0])
	selected := make(map[string]bool)
	for i := 1; i < len(args); i++ {
		name, _, inline := strings.Cut(args[i], "=")
		selected[name] = true
		if flag, ok := op.flag(name); ok {
			selected[flag.name] = true
			for _, alias := range flag.aliases {
				selected[alias] = true
			}
			if !inline && flag.takesValue {
				i++
			}
		}
	}
	options := op.appendFlags([]string{"--help"})
	switch args[0] {
	case "logs":
		options = append(options, d.Migrations...)
	case "down":
		return options
	}
	if d.mode == managedDeployment {
		options = append(options, managedServiceNames(args[0] == "logs")...)
	} else {
		for _, app := range d.Apps {
			options = append(options, app.Service)
		}
	}
	return slices.DeleteFunc(options, func(name string) bool { return selected[name] })
}
