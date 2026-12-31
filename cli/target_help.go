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
	if os.Getenv("CI") != "" {
		fmt.Fprintln(out, "\nCI ignores personal target selections.")
		fmt.Fprintln(out, "  Inspect services with forj use NAME ps.")
		fmt.Fprintln(out, "  Preview a deployment with forj deploy --target NAME --dry-run.")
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
		fmt.Fprintln(out, "  WARNING: selected destination unavailable or changed. Run forj use to inspect and select it again.")
	}
	fmt.Fprintln(out, "  Runtime: ps, logs, up, down, start, stop, restart and App commands such as about and route:list")
	fmt.Fprintln(out, "  Always local: dev, build, run, make:*, env:*, backup:*, project:*, atlas:*")
	if selection.Name == "" && err == nil {
		fmt.Fprintln(out, "  List targets with forj use. Select one with forj use NAME.")
		fmt.Fprintln(out, "  Preview with forj deploy --dry-run or inspect once with forj use NAME ps.")
		return ""
	}
	fmt.Fprintln(out, "  Inspect once with forj use NAME ps or switch back with forj use local.")
	if selection.Binding == "" && err == nil {
		fmt.Fprintln(out, "  Selected target: deploy, deploy:status, deploy:settings, deploy:unroute, deploy:rollback")
		fmt.Fprintln(out, "  Preview another target with forj deploy --target NAME --dry-run.")
	}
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
