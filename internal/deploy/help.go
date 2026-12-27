package deploy

import (
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"goforj.dev/internal/clioutput"
	"goforj.dev/project"
)

// deploymentOperations is shared by dispatch and help so the advertised commands stay executable.
var deploymentOperations = []struct{ name, summary, usage string }{
	{"up", "Start services in the background and wait for readiness", "[SERVICE...] [--build] [--wait-timeout SECONDS]"},
	{"deploy", "Rebuild and start the stack, running configured migrations first", ""},
	{"ps", "Show services and published ports", "[--all] [--format json]"},
	{"logs", "Read or follow service logs", "[SERVICE...] [--tail N] [--since TIME] [-f]"},
	{"restart", "Restart services", "[SERVICE...]"},
	{"stop", "Stop services and keep their containers", "[SERVICE...]"},
	{"start", "Start stopped services", "[SERVICE...]"},
	{"down", "Remove the stack and keep named volumes", ""},
}

// isDeploymentOperation reserves only stack commands, leaving other names available to Apps.
func isDeploymentOperation(name string) bool {
	for _, op := range deploymentOperations {
		if name == op.name {
			return true
		}
	}
	return false
}

// reservedAppName keeps help and completion consistent when the CLI owns the same name.
func reservedAppName(prefix, name string) bool {
	return isDeploymentOperation(name) || name == "help" || prefix == "forj" && name == "completion"
}

// deploymentAppPrefix adds the App selector only when the command would otherwise be ambiguous.
func deploymentAppPrefix(prefix, name string) string {
	if reservedAppName(prefix, name) {
		return prefix + " -- " + name
	}
	return prefix + " " + name
}

// deploymentAbout picks an executable example even when a Project has only named Apps
// or an App name takes precedence over the default App's about command.
func deploymentAbout[T any](prefix string, apps map[string]T) string {
	_, hasDefault := apps[project.DefaultAppName]
	_, namedAbout := apps["about"]
	if !hasDefault && len(apps) > 0 {
		prefix = deploymentAppPrefix(prefix, slices.Sorted(maps.Keys(apps))[0])
	} else if namedAbout {
		prefix = deploymentAppPrefix(prefix, project.DefaultAppName)
	}
	return prefix + " about"
}

// normalizeAppHelp matches source-mode help for named Apps. The default binary
// still controls its own help syntax for commands unknown to this binding.
func (d composeDeployment) normalizeAppHelp(args []string) []string {
	if len(args) < 2 || (args[0] != "help" && args[1] != "help") || slices.Contains(args, "--") {
		return args
	}
	if args[0] == "help" {
		if _, ok := d.Apps[args[1]]; ok && !isDeploymentOperation(args[1]) {
			return append(slices.Clone(args[1:]), "--help")
		}
		return args
	}
	if _, ok := d.Apps[args[0]]; ok && len(args) > 2 && args[1] == "help" {
		return append(append([]string{args[0]}, args[2:]...), "--help")
	}
	return args
}

// deploymentHelpRequest leaves App help to the deployed binary so it reflects the running version.
func deploymentHelpRequest(args []string) (string, bool) {
	if clioutput.IsRootHelp(args) {
		return "", true
	}
	if len(args) == 2 && args[0] == "help" && isDeploymentOperation(args[1]) {
		return args[1], true
	}
	return args[0], isDeploymentOperation(args[0]) && (slices.Contains(args[1:], "--help") || slices.Contains(args[1:], "-h"))
}

// sourceProject keeps help and tab completion focused on the command that ships source edits.
func (d composeDeployment) sourceProject(prefix string) bool {
	return d.generated && prefix == "forj --env production"
}

// help is available before the first start, even on a workstation without Docker.
func (d composeDeployment) help(out io.Writer, prefix, operation string) error {
	var b strings.Builder
	fmt.Fprintf(&b, "Compose deployment · %s · %s\n", d.Project, targetLabel(d.Host))
	source := d.sourceProject(prefix)
	if source && (operation == "" || operation == "deploy" || operation == "up") {
		fmt.Fprintln(&b, "Run forj deploy from the Project root to ship source changes.")
		if operation != "up" {
			fmt.Fprintf(&b, "%s up uses the saved release.\n", prefix)
		}
	}
	if operation != "" {
		for _, op := range deploymentOperations {
			if op.name == operation {
				fmt.Fprintf(&b, "\n%s\n  %s\n", strings.TrimSpace(prefix+" "+op.name+" "+op.usage), op.summary)
				break
			}
		}
	} else {
		fmt.Fprintf(&b, "\n%s COMMAND\n", prefix)
		for _, op := range deploymentOperations {
			if source && op.name == "deploy" {
				continue
			}
			fmt.Fprintf(&b, "  %-9s %s\n", op.name, op.summary)
		}
		fmt.Fprintln(&b, "\nApp commands")
		fmt.Fprintf(&b, "  %s\n", deploymentAbout(prefix, d.Apps))
		for _, name := range slices.Sorted(maps.Keys(d.Apps)) {
			fmt.Fprintf(&b, "  %s --help\n", deploymentAppPrefix(prefix, name))
		}
		fmt.Fprintf(&b, "\nFollow logs with %s logs -f\n", prefix)
	}
	if operation == "" || operation == "deploy" || operation == "up" {
		if d.portable(prefix) {
			fmt.Fprintln(&b, "Use forj up to start this release. To replace a different release with this bundle, run forj deploy here.")
			fmt.Fprintln(&b, "To ship source changes, run forj deploy in the Project root.")
			fmt.Fprintln(&b, "To close ports from a previous bundle, use forj deploy --publish none in the new bundle without port mappings.")
		}
		if source && operation == "deploy" {
			fmt.Fprintln(&b, "This command rebuilds the saved bundle and leaves source edits out.")
		}
		if d.generated && d.Publish != "" {
			fmt.Fprintln(&b, "Use forj deploy --publish from the Project root to replace the public ports. Use --publish none to remove them.")
		}
		if source && operation == "up" {
			fmt.Fprintf(&b, "After a portable render, %s up uses the saved release if production settings still match.\n", prefix)
		} else if source && operation == "" {
			fmt.Fprintln(&b, "Check service health and release history with forj deploy:status")
		} else if !source && len(d.Migrations) > 0 {
			fmt.Fprintf(&b, "Use %s deploy to run migrations before replacing Apps.\n", prefix)
		}
	}
	_, err := io.WriteString(out, b.String())
	return err
}

// Hint is shown only on a usage failure so a valid App command always wins.
func Hint(args []string, bound bool) string {
	original := args
	prefix := "forj"
	switch {
	case len(args) > 1 && args[0] == "--env":
		prefix += " --env " + args[1]
		args = args[2:]
	case len(args) > 0 && strings.HasPrefix(args[0], "--env="):
		prefix += " --env " + strings.TrimPrefix(args[0], "--env=")
		args = args[1:]
	}
	if len(args) == 0 {
		return ""
	}
	if bound && args[0] == "deploy:status" {
		if prefix == "forj --env production" {
			if deployment, err := selectDeployment(original); err == nil && deployment != nil && !deployment.generated {
				return "Run forj --env production ps to inspect this Compose project."
			}
			return "Run forj deploy:status from the Project root."
		}
		return "Run " + prefix + " ps here. Release history lives in the deploying checkout."
	}
	if bound {
		switch args[0] {
		case "deploy:rollback", "deploy:unroute":
			return "Run forj " + args[0] + " from the Project root in the checkout that deployed this release."
		case "deploy:render", "deploy:ci", "deploy:listen":
			return "Run forj " + args[0] + " --help from the Project root."
		}
	}
	if !bound && len(args) > 1 && args[0] == "deploy" {
		switch args[1] {
		case "status", "rollback", "unroute", "render", "ci", "listen":
			return "Run forj deploy:" + args[1]
		case "logs":
			return "Run forj --env production logs -f"
		}
	}
	switch args[0] {
	case "deploy:logs", "deploy:log":
		if !bound {
			prefix = "forj --env production"
		}
		return "Run " + prefix + " logs -f"
	case "migrate:status":
		return "Preview pending migrations with " + prefix + " migrate --dry-run"
	}
	return ""
}

// Completions only suggests names from disk. Tab must never start Docker or execute an App.
func Completions(args []string, prefix string) ([]string, bool) {
	if len(args) == 1 && args[0] == "--env" || len(args) == 0 && strings.HasPrefix(prefix, "--env=") {
		entries, _ := os.ReadDir("deploy")
		var names []string
		for _, entry := range entries {
			name, ok := strings.CutSuffix(entry.Name(), ".yml")
			if !ok || !entry.Type().IsRegular() || !project.IsSafeAppName(name) {
				continue
			}
			if len(args) == 0 {
				name = "--env=" + name
			}
			names = append(names, name)
		}
		return names, true
	}
	d, err := selectDeployment(args)
	if err != nil || d == nil {
		return nil, err != nil
	}
	args = d.args
	if len(args) > 0 && args[0] == "--" {
		if len(args) == 1 {
			return slices.Sorted(maps.Keys(d.Apps)), true
		}
		if _, ok := d.Apps[args[1]]; ok && len(args) == 2 {
			return []string{"--help", "about"}, true
		}
		return nil, true
	}
	if len(args) == 0 || len(args) == 1 && args[0] == "help" {
		names := []string{"--help"}
		for _, op := range deploymentOperations {
			if op.name == "deploy" && d.sourceProject(d.prefix) {
				continue
			}
			names = append(names, op.name)
		}
		escaped := false
		for name := range d.Apps {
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
			_, namedAbout := d.Apps["about"]
			if _, ok := d.Apps[project.DefaultAppName]; ok && !namedAbout {
				names = append(names, "about")
			}
		}
		return names, true
	}
	if len(args) != 1 {
		return nil, true
	}
	if !isDeploymentOperation(args[0]) {
		if _, ok := d.Apps[args[0]]; ok {
			return []string{"--help", "about"}, true
		}
		return nil, true
	}
	options := []string{"--help"}
	switch args[0] {
	case "logs":
		options = append(options, "-f", "--follow", "--tail", "--since")
		options = append(options, d.Migrations...)
	case "ps":
		options = append(options, "--all", "--format", "--quiet")
	case "up":
		options = append(options, "--build", "--pull", "--scale", "--wait-timeout")
	case "deploy":
		if d.portable(d.prefix) {
			options = append(options, "--publish=none")
		}
		return options, true
	case "down":
		return options, true
	}
	for _, app := range d.Apps {
		options = append(options, app.Service)
	}
	return options, true
}
