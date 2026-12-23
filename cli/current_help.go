package cli

import (
	"fmt"
	"os"

	"goforj.dev/internal/build"
	"goforj.dev/project"
)

// printCurrentAppHelp prepares source Apps serially because Wire and API indexing
// share Project outputs and use the active App from the process environment.
func printCurrentAppHelp(apps []string, run build.RunCmd) {
	results := make([]appHelpResult, 0, len(apps))
	multi := len(apps) > 1
	for _, name := range apps {
		if !isConventionalSourceApp(name) {
			output, err := runAppHelpForApp(name, multi, appHelpTimeout)
			results = append(results, appHelpResult{app: name, output: output, err: err})
			continue
		}
		// A standalone cmd utility can ignore --help and perform unrelated work.
		if info, err := os.Stat(project.AppForName(name).AppDir); err != nil || !info.IsDir() {
			continue
		}
		output, err := currentAppHelp(run, name, multi)
		if _, ok := parseGeneratedAppHelp(name, output); err == nil && ok {
			results = append(results, appHelpResult{app: name, output: output})
			continue
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "Could not run help for %s. Showing commands from source. %v\n", name, err)
		}
		catalog := discoverCommands(name)
		results = append(results, appHelpResult{app: name, output: catalog.sourceHelp(name, multi), partial: catalog.partial})
	}
	_ = renderGeneratedAppHelp(results)
}

// currentAppHelp keeps display-only help variables out of the build fingerprint.
// A subsequent delegated command can reuse the same manifest.
func currentAppHelp(run build.RunCmd, name string, multi bool) (string, error) {
	previous, set := os.LookupEnv("FORJ_APP")
	defer func() {
		if set {
			_ = os.Setenv("FORJ_APP", previous)
		} else {
			_ = os.Unsetenv("FORJ_APP")
		}
	}()
	run.Root = "."
	if name == project.DefaultAppName {
		if previous != "" && previous != name {
			if err := os.Unsetenv("FORJ_APP"); err != nil {
				return "", err
			}
		}
		run.Env = delegatedAppEnv()
	} else {
		if err := os.Setenv("FORJ_APP", name); err != nil {
			return "", err
		}
		run.Env = withAppEnv(delegatedAppEnv(), name)
	}
	var output string
	err := run.RunHelp(func(path string) error {
		var err error
		output, err = probeAppHelp(path, name, multi, appHelpTimeout)
		return err
	})
	return output, err
}
