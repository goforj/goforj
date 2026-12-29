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
	{"up", "Start services in the background and wait for readiness", "[SERVICE...] [--build] [--pull POLICY] [--scale SERVICE=N] [--wait-timeout SECONDS]"},
	{"deploy", "Rebuild and start the stack, running configured migrations first", ""},
	{"ps", "Show services and published ports", "[--all] [--format json] [--quiet]"},
	{"logs", "Read or follow service logs", "[SERVICE...] [--tail N] [--since TIME] [-f]"},
	{"restart", "Restart services", "[SERVICE...]"},
	{"stop", "Stop services and keep their containers", "[SERVICE...]"},
	{"start", "Start stopped services", "[SERVICE...]"},
	{"down", "Remove the stack and keep named volumes", ""},
}

// operationFlags keeps completion and validation on the same per-command allowlist.
func operationFlags(op string) []string {
	switch op {
	case "logs":
		return []string{"-f", "--follow", "--tail", "--since"}
	case "ps":
		return []string{"-a", "--all", "--format", "-q", "--quiet"}
	case "up", "deploy":
		return []string{"--build", "--pull", "--scale", "--wait-timeout"}
	}
	return nil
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
	return isDeploymentOperation(name) || name == "help" ||
		prefix == "forj" && (name == "completion" || name == "use") ||
		prefix == "" && (name == "exit" || name == "use" || name == "forj")
}

// deploymentAppPrefix adds the App selector only when the command would otherwise be ambiguous.
func deploymentAppPrefix(prefix, name string) string {
	if reservedAppName(prefix, name) {
		return strings.TrimSpace(prefix + " -- " + name)
	}
	return strings.TrimSpace(prefix + " " + name)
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
	return strings.TrimSpace(prefix + " about")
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

// help shares operation descriptions across scripts, bundles and the interactive prompt.
func (d selectedDeployment) help(out io.Writer, operation string) error {
	var b strings.Builder
	prefix := d.prefix
	if prefix != "" {
		fmt.Fprintf(&b, "Compose deployment · %s · %s\n", d.Project, targetLabel(d.Host))
		prefix += " "
	}
	if d.saved && (operation == "" || operation == "deploy" || operation == "up") {
		fmt.Fprintln(&b, "Run forj deploy from the Project root to ship source changes.")
		if operation != "up" {
			fmt.Fprintf(&b, "%sup uses the saved release.\n", prefix)
		}
	}
	if operation != "" {
		for _, op := range deploymentOperations {
			if op.name == operation && !(d.saved && op.name == "deploy") {
				fmt.Fprintf(&b, "\n%s\n  %s\n", strings.TrimSpace(prefix+op.name+" "+op.usage), op.summary)
				break
			}
		}
	} else {
		if prefix == "" {
			fmt.Fprintln(&b, "Commands")
		} else {
			fmt.Fprintf(&b, "\n%sCOMMAND\n", prefix)
		}
		for _, op := range deploymentOperations {
			if d.saved && op.name == "deploy" {
				continue
			}
			fmt.Fprintf(&b, "  %-9s %s\n", op.name, op.summary)
		}
		if prefix == "" {
			fmt.Fprintln(&b, "  exit      Return to your shell")
		}
		fmt.Fprintln(&b, "\nApp commands")
		fmt.Fprintf(&b, "  %s\n", deploymentAbout(d.prefix, d.Apps))
		for _, name := range slices.Sorted(maps.Keys(d.Apps)) {
			fmt.Fprintf(&b, "  %s --help\n", deploymentAppPrefix(d.prefix, name))
		}
		if prefix == "" {
			fmt.Fprintln(&b, "\nFollow logs with logs -f. Press Ctrl+C to return to the prompt.")
		} else {
			fmt.Fprintf(&b, "\nFollow logs with %slogs -f\n", prefix)
		}
	}
	if operation == "" || operation == "deploy" || operation == "up" {
		if d.portable(d.prefix) {
			fmt.Fprintln(&b, "Use forj up to start this release. To replace a different release with this bundle, run forj deploy here.")
			fmt.Fprintln(&b, "To ship source changes, run forj deploy in the Project root.")
			fmt.Fprintln(&b, "To close ports from a previous bundle, use forj deploy --publish none in the new bundle without port mappings.")
		}
		if d.generated && d.Publish != "" {
			fmt.Fprintln(&b, "Use forj deploy --publish from the Project root to replace the public ports. Use --publish none to remove them.")
		}
		if d.saved && operation == "up" {
			fmt.Fprintf(&b, "After a portable render, %sup uses the saved release if production settings still match.\n", prefix)
		} else if d.saved && operation == "" && prefix != "" {
			fmt.Fprintln(&b, "Check service health and release history with forj deploy:status")
		} else if !d.saved && len(d.Migrations) > 0 {
			fmt.Fprintf(&b, "Use %sdeploy to run migrations before replacing Apps.\n", prefix)
		}
	}
	if strings.HasPrefix(d.prefix, "forj use ") && (operation == "" || changesStack(operation)) {
		fmt.Fprintf(&b, "One-off commands run without confirmation. For prompts, open a console with %s.\n", d.prefix)
	}
	_, err := io.WriteString(out, b.String())
	return err
}

// Hint is shown only on a usage failure so a valid App command always wins.
func Hint(args []string, bound bool) string {
	original := args
	prefix := "forj"
	if len(args) > 1 && args[0] == "use" {
		prefix += " use " + args[1]
		args = args[2:]
	}
	if len(args) == 0 {
		return ""
	}
	if bound {
		switch args[0] {
		case "status":
			return "Run " + prefix + " ps to inspect services."
		case "deploy:status", "deploy:rollback", "deploy:unroute":
			if prefix != "forj" {
				d, err := selectDeployment(original)
				if err != nil || d == nil || !d.saved {
					return "Run " + prefix + " ps to inspect this Compose project."
				}
				if args[0] == "deploy:status" {
					return "Run forj deploy:status from the Project root."
				}
			} else if args[0] == "deploy:status" {
				return "Run forj ps here. Release history lives in the deploying checkout."
			}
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
			return "Run forj use production logs -f"
		}
	}
	switch args[0] {
	case "deploy:logs", "deploy:log":
		if !bound {
			prefix = "forj use production"
		}
		return "Run " + prefix + " logs -f"
	case "migrate:status":
		return "Preview pending migrations with " + prefix + " migrate --dry-run"
	}
	return ""
}

// targetNames keeps the offline target list and shell completion in the same order.
func targetNames() ([]string, error) {
	entries, err := os.ReadDir("deploy")
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".yml")
		if ok && entry.Type().IsRegular() && project.IsSafeAppName(name) {
			names = append(names, name)
		}
	}
	return names, nil
}

// Completions only suggests names from disk. Tab must never start Docker or execute an App.
func Completions(args []string) ([]string, bool) {
	if len(args) == 1 && args[0] == "use" {
		names, _ := targetNames()
		return append(names, "--help"), true
	}
	d, err := selectDeployment(args)
	if err != nil || d == nil {
		return nil, err != nil
	}
	return d.completions(d.args), true
}

// completions uses the same set of Apps throughout a console session.
func (d selectedDeployment) completions(args []string) []string {
	if len(args) > 0 && args[0] == "--" {
		if len(args) == 1 {
			return slices.Sorted(maps.Keys(d.Apps))
		}
		if _, ok := d.Apps[args[1]]; ok && len(args) == 2 {
			return []string{"--help", "about"}
		}
		return nil
	}
	if len(args) == 0 || len(args) == 1 && args[0] == "help" {
		names := []string{"--help"}
		for _, op := range deploymentOperations {
			if op.name == "deploy" && d.saved {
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
		return names
	}
	if len(args) != 1 {
		return nil
	}
	if !isDeploymentOperation(args[0]) {
		if _, ok := d.Apps[args[0]]; ok {
			return []string{"--help", "about"}
		}
		return nil
	}
	options := []string{"--help"}
	if args[0] != "deploy" {
		options = append(options, operationFlags(args[0])...)
	}
	switch args[0] {
	case "logs":
		options = append(options, d.Migrations...)
	case "deploy":
		if d.portable(d.prefix) {
			options = append(options, "--publish=none")
		}
		return options
	case "down":
		return options
	}
	for _, app := range d.Apps {
		options = append(options, app.Service)
	}
	return options
}
