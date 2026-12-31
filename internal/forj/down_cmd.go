package forj

import (
	"fmt"
	"os"

	"github.com/goforj/execx"
	"goforj.dev/command"
	"goforj.dev/console"
	"goforj.dev/internal/logger"
	"goforj.dev/project"
)

// DownCmd runs a project's configured development teardown tasks.
type DownCmd struct {
	logger *logger.AppLogger
}

// Define declares the command-line contract used for registration.
func (c *DownCmd) Define(cmd *command.Command) {
	cmd.Name("down").Group("services").Summary("Tear down resources in the current target")
}

// NewDownCmd constructs the down cmd with its required dependencies.
func NewDownCmd(logger *logger.AppLogger) *DownCmd {
	return &DownCmd{logger: logger}
}

// Run executes dev_down tasks to tear down resources.
func (c *DownCmd) Run() error {
	config, err := project.LoadProjectConfig()
	if err != nil {
		return err
	}

	tasks := effectiveDevDownTasks(config)
	if len(tasks) == 0 {
		console.Warnf("No dev down tasks defined in .goforj.yml")
		return nil
	}

	console.Actionf("Bringing down resources")
	return runDevelopmentResources(tasks)
}

// runDevelopmentResources streams Compose output directly so redirected logs remain plain text.
func runDevelopmentResources(tasks []project.DevTask) error {
	for _, task := range tasks {
		console.Infof("%s", task.Name)
		res, err := execx.Command("bash", "-c", task.Cmd).
			EnvInherit().
			StdinReader(os.Stdin).
			StdoutWriter(os.Stdout).
			StderrWriter(os.Stderr).
			Run()
		if err != nil {
			return fmt.Errorf("development task '%s' failed: %v", task.Name, err)
		}
		if !res.OK() {
			return fmt.Errorf("development task '%s' failed with exit code %d", task.Name, res.ExitCode)
		}
	}

	return nil
}
