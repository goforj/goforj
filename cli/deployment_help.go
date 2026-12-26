package cli

import (
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"goforj.dev/internal/forj"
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

// deploymentHelpRequest leaves App help to the deployed binary so it reflects the running version.
func deploymentHelpRequest(args []string) (string, bool) {
	if isRootHelp(args) {
		return "", true
	}
	if len(args) == 2 && args[0] == "help" && isDeploymentOperation(args[1]) {
		return args[1], true
	}
	return args[0], isDeploymentOperation(args[0]) && (slices.Contains(args[1:], "--help") || slices.Contains(args[1:], "-h"))
}

// help is available before the first start, even on a workstation without Docker.
func (d composeDeployment) help(out io.Writer, prefix, operation string) error {
	var b strings.Builder
	fmt.Fprintf(&b, "Compose deployment · %s · %s\n", d.Project, forj.DeploymentTargetLabel(d.Host))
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
			fmt.Fprintf(&b, "  %-9s %s\n", op.name, op.summary)
		}
		fmt.Fprintln(&b, "\nRun a command in a ready App")
		if _, ok := d.Apps[project.DefaultAppName]; ok {
			fmt.Fprintf(&b, "  %s about\n", prefix)
		}
		for _, name := range slices.Sorted(maps.Keys(d.Apps)) {
			fmt.Fprintf(&b, "  %s %s --help\n", prefix, name)
		}
		fmt.Fprintf(&b, "\nFollow logs with %s logs -f\n", prefix)
	}
	if operation == "" || operation == "deploy" || operation == "up" {
		if d.portable(prefix) {
			fmt.Fprintln(&b, "To close ports from a previous bundle, use forj deploy --publish none in the new bundle without port mappings.")
		}
		if d.generated && d.Domain != "" {
			fmt.Fprintln(&b, "Use forj deploy from the Project root to update managed HTTPS.")
		}
		if d.generated && d.Publish != "" {
			fmt.Fprintln(&b, "Use forj deploy --publish from the Project root to replace the public ports. Use --publish none to remove them.")
		}
		if d.generated && (d.Domain != "" || d.Publish != "") {
			fmt.Fprintf(&b, "After a portable render, %s up uses the saved release if production settings still match.\n", prefix)
		} else if len(d.Migrations) > 0 {
			fmt.Fprintf(&b, "Use %s deploy to run migrations before replacing Apps.\n", prefix)
		}
	}
	_, err := io.WriteString(out, b.String())
	return err
}

// deploymentCompletions only suggests names from disk. Tab must never start Docker or execute an App.
func deploymentCompletions(args []string, prefix string) ([]string, bool) {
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
	if len(args) == 0 || len(args) == 1 && args[0] == "help" {
		names := []string{"--help"}
		for _, op := range deploymentOperations {
			names = append(names, op.name)
		}
		if len(args) == 0 {
			names = append(names, "help")
			for name := range d.Apps {
				names = append(names, name)
			}
			if _, ok := d.Apps[project.DefaultAppName]; ok {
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
