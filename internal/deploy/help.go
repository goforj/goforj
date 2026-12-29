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
	{"ps", "Show service status and published ports", "[--all] [--format json] [--quiet]"},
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

// operationFlagTakesValue keeps option values out of the service names seen by completion.
func operationFlagTakesValue(flag string) bool {
	switch flag {
	case "--pull", "--scale", "--wait-timeout", "--tail", "--since", "--format":
		return true
	}
	return false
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

// appCommandHelp recognizes requests for command examples, never proof that an App is read-only.
func appCommandHelp(args []string) bool {
	return len(args) == 2 && !slices.Contains(args, "--") &&
		(args[0] == "help" || args[1] == "--help" || args[1] == "-h")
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
	if operation == "" {
		if prefix == "" {
			fmt.Fprintln(&b, "Commands")
		} else {
			fmt.Fprintf(&b, "\n%sCOMMAND\n", prefix)
		}
	}
	for _, op := range deploymentOperations {
		if d.saved && op.name == "deploy" {
			continue
		}
		if d.saved && op.name == "up" {
			op.summary = "Start the saved release and wait for readiness"
		}
		if operation == "" {
			fmt.Fprintf(&b, "  %-9s %s\n", op.name, op.summary)
		} else if op.name == operation {
			if prefix != "" {
				fmt.Fprintln(&b)
			}
			fmt.Fprintf(&b, "%s\n  %s\n", strings.TrimSpace(prefix+op.name+" "+op.usage), op.summary)
			break
		}
	}
	if operation == "" {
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
		d.writeReleaseHelp(&b, operation, prefix)
	}
	if strings.HasPrefix(d.prefix, "forj use ") && (operation == "" || changesStack(operation)) {
		fmt.Fprintf(&b, "One-off commands run without confirmation. For prompts, open a console with %s.\n", d.prefix)
	}
	_, err := io.WriteString(out, b.String())
	return err
}

// writeReleaseHelp keeps source builds distinct from restarting an existing release.
func (d selectedDeployment) writeReleaseHelp(out io.Writer, operation, prefix string) {
	if d.saved {
		if operation == "deploy" {
			fmt.Fprintf(out, "%sup uses the saved release.\n", prefix)
		}
		if prefix == "" {
			fmt.Fprintln(out, "To ship changes, type exit and run forj deploy from the Project root.")
			return
		}
		fmt.Fprintln(out, "Run forj deploy from the Project root to ship source changes.")
		switch operation {
		case "up":
			fmt.Fprintf(out, "After a portable render, %sup uses the saved release if production settings still match.\n", prefix)
		case "":
			fmt.Fprintln(out, "Check service health and release history with forj deploy:status")
		}
	} else {
		if d.portable(d.prefix) {
			fmt.Fprintln(out, "Use forj up to start this release. To replace a different release with this bundle, run forj deploy here.")
			fmt.Fprintln(out, "To ship source changes, run forj deploy in the Project root.")
			fmt.Fprintln(out, "To close ports from a previous bundle, use forj deploy --publish none in the new bundle without port mappings.")
		}
		if len(d.Migrations) > 0 {
			fmt.Fprintf(out, "Use %sdeploy to run migrations before replacing Apps.\n", prefix)
		}
	}
	if d.generated && d.Publish != "" {
		fmt.Fprintln(out, "Use forj deploy --publish from the Project root to replace the public ports. Use --publish none to remove them.")
	}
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
	if !isDeploymentOperation(args[0]) {
		if _, ok := d.Apps[args[0]]; ok && len(args) == 1 {
			return []string{"--help", "about"}
		}
		return nil
	}
	if args[0] == "deploy" {
		if len(args) != 1 {
			return nil
		}
		options := []string{"--help"}
		if d.portable(d.prefix) {
			options = append(options, "--publish=none")
		}
		return options
	}
	if err := d.validateOperation(args); err != nil {
		return nil
	}
	selected := make(map[string]bool)
	for i := 1; i < len(args); i++ {
		name, _, inline := strings.Cut(args[i], "=")
		selected[name] = true
		if !inline && operationFlagTakesValue(name) {
			i++
		}
	}
	for _, pair := range [][2]string{{"-f", "--follow"}, {"-a", "--all"}, {"-q", "--quiet"}} {
		if selected[pair[0]] || selected[pair[1]] {
			selected[pair[0]], selected[pair[1]] = true, true
		}
	}
	options := append([]string{"--help"}, operationFlags(args[0])...)
	switch args[0] {
	case "logs":
		options = append(options, d.Migrations...)
	case "down":
		return options
	}
	for _, app := range d.Apps {
		options = append(options, app.Service)
	}
	return slices.DeleteFunc(options, func(name string) bool { return selected[name] })
}
