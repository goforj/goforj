package cli

import (
	"fmt"
	"io"
	"os"

	"goforj.dev/internal/deploy"
)

// scopedAppCommand preserves App commands that share newly introduced deployment names.
func scopedAppCommand(args []string) bool {
	if len(args) == 0 {
		return false
	}
	if args[0] == "help" {
		return scopedAppCommand(args[1:])
	}
	return deploy.AppOwnedCommand(args[0])
}

// printTargetHelp takes one offline snapshot for the banner and every App hint.
// An empty result allows local help to run the checkout's own binaries.
func printTargetHelp(out io.Writer) string {
	defer fmt.Fprintln(out)
	if os.Getenv("CI") != "" {
		fmt.Fprintln(out, "\nCI ignores personal target selections.")
		fmt.Fprintln(out, "  Inspect       forj use NAME ps")
		fmt.Fprintln(out, "  Preview       forj deploy --target NAME --dry-run")
		return "NAME"
	}
	selection, err := deploy.SelectionStatus()
	name := selection.Name
	if err != nil && name == "" {
		name = "unavailable (run forj use)"
	} else if name == "" {
		name = "local"
	}
	fmt.Fprintf(out, "\nCurrent target: %s\n", name)
	if err != nil {
		fmt.Fprintln(out, "  WARNING: selected destination unavailable or changed.")
		fmt.Fprintln(out, "  Run forj use to inspect targets before selecting one again.")
	}
	managed := selection.Name != "" && selection.Binding == "" && err == nil
	fmt.Fprintln(out, "  Services      ps, logs, up, down, start, stop, restart")
	fmt.Fprintln(out, "  Apps          about, route:list and other App commands")
	if managed {
		fmt.Fprintln(out, "  Deployment    deploy, deploy:status, deploy:rollback")
		fmt.Fprintln(out, "                deploy:settings, deploy:unroute")
	}
	fmt.Fprintln(out, "  Always local  dev, build, run, make:*, env:*, backup:*, project:*, atlas:*")
	if selection.Name == "" && err == nil {
		if name := deploy.LocalDeployDefault(); name != "" {
			fmt.Fprintf(out, "  Deployment    forj deploy targets %s\n", name)
		}
		fmt.Fprintln(out, "  Targets       forj use to list, forj use NAME to select")
		fmt.Fprintln(out, "  Preview       forj deploy --dry-run")
		fmt.Fprintln(out, "  Inspect once  forj use NAME ps")
		return ""
	}
	fmt.Fprintln(out, "  Inspect once  forj use NAME ps")
	if managed {
		fmt.Fprintln(out, "  Preview       forj deploy --target NAME --dry-run")
	}
	fmt.Fprintln(out, "  Switch back   forj use local")
	if err != nil && selection.Name == "" {
		return "NAME"
	}
	return selection.Name
}

// printSourceAppCatalogs keeps selected-target root help free of App execution and builds.
func printSourceAppCatalogs(apps []string, target string) {
	for _, app := range apps {
		if !isConventionalSourceApp(app) {
			continue
		}
		catalog := discoverCommands(app)
		fmt.Print(catalog.sourceHelp(app, len(apps) > 1))
		if catalog.partial {
			fmt.Fprintf(os.Stderr, "Some commands could not be read from source. For deployed help, run forj use %s -- %s --help\n", target, app)
		}
	}
}
