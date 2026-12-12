// Package main owns container lifetimes for rendered integration suites.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"goforj.dev/internal/logger"
	"goforj.dev/internal/testexec"
	"goforj.dev/internal/testkit"
	"goforj.dev/internal/testkit/services"
)

// main keeps Docker dependencies out of framework startup and unrelated tests.
func main() {
	var suite testexec.RenderedSuite
	if len(os.Args) != 2 || os.Args[1] != "rendered" || json.NewDecoder(os.Stdin).Decode(&suite) != nil || len(suite.Steps) == 0 {
		fmt.Fprintln(os.Stderr, "expected a rendered integration suite from forj")
		os.Exit(2)
	}
	if err := run(suite); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run tears down the services even when a test or environment update fails.
func run(suite testexec.RenderedSuite) error {
	stack, err := services.StartRenderedComposeServices(suite.Directory, testkit.ConsoleLogf(suite.Silent))
	if err != nil {
		return err
	}
	defer stack.Stop()
	if err := stack.ApplyHostEnvOverrides([]string{filepath.Join(suite.Directory, ".env")}); err != nil {
		return err
	}
	workspace := testexec.NewWorkspace(logger.NewAppLogger(), suite.Silent, suite.Directory, suite.Caches)
	for _, step := range suite.Steps {
		if step.Environment == nil {
			step.Environment = map[string]string{}
		}
		for key, value := range stack.EnvOverrides() {
			step.Environment[key] = value
		}
		if !suite.Silent {
			testkit.PrintSubsection(fmt.Sprintf("%s integration tests", step.Name))
		}
		if err := workspace.RunStreaming(step); err != nil {
			return err
		}
	}
	return nil
}
