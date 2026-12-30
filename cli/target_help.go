package cli

import (
	"fmt"
	"io"

	"goforj.dev/internal/deploy/targets"
)

// scopedComposeCommand preserves App-owned commands that share newly introduced lifecycle names.
func scopedComposeCommand(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "ps", "logs", "start", "stop", "restart":
		return true
	default:
		return false
	}
}

// printTargetHelp exposes the checkout selection without consulting Docker or displaying transport details.
func printTargetHelp(out io.Writer) bool {
	selection, err := targets.Active()
	name := selection.Name
	if err != nil {
		name = "unavailable (run forj use)"
	} else if name == "" {
		name = "local"
	}
	fmt.Fprintf(out, "\nCurrent target: %s\n", name)
	fmt.Fprintln(out, "  Runtime: up, down, ps, logs, start, stop, restart, and App commands such as about, route:list, and migrate.")
	fmt.Fprintln(out, "  Always local: dev, build, run, new, generate, render, env:*, make:*, project:*, and atlas:*.")
	fmt.Fprintln(out, "  Select a target with forj use <name>. Return to local with forj use local.")
	fmt.Fprintln(out, "  deploy, deploy:status, and deploy:rollback use the selected target. Pass --target NAME to choose another.")
	return selection.Name != "" || err != nil
}

// printSourceAppCatalogs keeps selected-target root help free of App execution and builds.
func printSourceAppCatalogs(apps []string) {
	for _, app := range apps {
		if !isConventionalSourceApp(app) {
			continue
		}
		catalog := discoverCommands(app)
		fmt.Print(catalog.sourceHelp(app, len(apps) > 1))
		if catalog.partial {
			reportPartial(app)
		}
	}
}
