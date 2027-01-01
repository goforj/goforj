package forj

import (
	"strings"

	"goforj.dev/command"
	"goforj.dev/console"
	"goforj.dev/project"
)

// UpCmd starts only the development Compose services selected by the Project.
type UpCmd struct{}

// Define pairs the development resource command with forj down.
func (c *UpCmd) Define(cmd *command.Command) {
	cmd.Name("up").Group("services").Summary("Start services in the current target")
}

// Run reuses the dev profile selection without running migrations or starting watchers.
func (c *UpCmd) Run() error {
	config, err := project.LoadProjectConfig()
	if err != nil {
		return err
	}
	for _, task := range effectiveDevPreTasks(config) {
		if strings.TrimSpace(task.Name) == "Run Docker Compose" {
			return runDevelopmentResources([]project.DevTask{task})
		}
	}
	console.Infof("No development Compose services selected. Run forj dev to start development watchers.")
	return nil
}
