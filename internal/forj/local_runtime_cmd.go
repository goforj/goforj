package forj

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"

	"goforj.dev/command"
	"goforj.dev/console"
	"goforj.dev/internal/build"
	"goforj.dev/internal/compose"
	"goforj.dev/project"
)

// PSCmd lists containers in the current local Compose Project.
type PSCmd struct {
	All      bool
	Quiet    bool
	Format   string
	Services []string
}

// Define exposes inspection flags without accepting Compose project overrides.
func (c *PSCmd) Define(cmd *command.Command) {
	cmd.Name("ps").Group("services").Summary("List containers in the current target")
	cmd.Flag(&c.All).Alias("a").Help("Include stopped containers")
	cmd.Flag(&c.Quiet).Alias("q").Help("Print container IDs")
	cmd.Flag(&c.Format).Help("Output format: table or json")
	cmd.Arg(&c.Services).Optional().Help("Limit output to these services")
}

// Run inspects only the Project selected by its conventional development Compose task.
func (c *PSCmd) Run(ctx context.Context) error {
	args := []string{}
	if c.All {
		args = append(args, "--all")
	}
	if c.Quiet {
		args = append(args, "--quiet")
	}
	if c.Format != "" {
		if c.Format != "table" && c.Format != "json" {
			return fmt.Errorf("format must be table or json")
		}
		args = append(args, "--format="+c.Format)
	}
	return runLocalCompose(ctx, "ps", args, c.Services)
}

// LogsCmd streams service logs in the current local Compose Project.
type LogsCmd struct {
	Follow   bool
	Since    string
	Tail     string
	Services []string
}

// Define exposes log filters while keeping Compose project selection fixed.
func (c *LogsCmd) Define(cmd *command.Command) {
	cmd.Name("logs").Group("services").Summary("Show service logs in the current target")
	cmd.Flag(&c.Follow).Alias("f").Help("Follow log output")
	cmd.Flag(&c.Since).Help("Show logs since this timestamp or duration")
	cmd.Flag(&c.Tail).Default(compose.DefaultLogTail).Help("Number of recent lines per service, or all")
	cmd.Arg(&c.Services).Optional().Help("Limit output to these services")
}

// Run streams directly so follow mode preserves the caller's terminal behavior.
func (c *LogsCmd) Run(ctx context.Context) error {
	tail := c.Tail
	if tail == "" {
		tail = compose.DefaultLogTail
	}
	if !compose.ValidLogTail(tail) {
		return fmt.Errorf("tail must be a non-negative integer or all")
	}
	args := []string{"--tail=" + tail}
	if c.Follow {
		args = append(args, "--follow")
	}
	if c.Since != "" {
		args = append(args, "--since="+c.Since)
	}
	return runLocalCompose(ctx, "logs", args, c.Services)
}

// StartCmd starts existing containers in the current local Compose Project.
type StartCmd struct{ Services []string }

// Define keeps start separate from up, which can create containers.
func (c *StartCmd) Define(cmd *command.Command) {
	cmd.Name("start").Group("services").Summary("Start existing containers in the current target")
	cmd.Arg(&c.Services).Optional().Help("Limit the operation to these services")
}

// Run starts existing containers without creating new services or running setup tasks.
func (c *StartCmd) Run(ctx context.Context) error {
	return runLocalCompose(ctx, "start", nil, c.Services)
}

// StopCmd stops existing containers in the current local Compose Project.
type StopCmd struct{ Services []string }

// Define preserves containers for a later start.
func (c *StopCmd) Define(cmd *command.Command) {
	cmd.Name("stop").Group("services").Summary("Stop containers in the current target")
	cmd.Arg(&c.Services).Optional().Help("Limit the operation to these services")
}

// Run stops containers without invoking owner-defined teardown tasks.
func (c *StopCmd) Run(ctx context.Context) error {
	return runLocalCompose(ctx, "stop", nil, c.Services)
}

// RestartCmd restarts existing containers in the current local Compose Project.
type RestartCmd struct{ Services []string }

// Define exposes restart without a rebuild or a new deployment.
func (c *RestartCmd) Define(cmd *command.Command) {
	cmd.Name("restart").Group("services").Summary("Restart containers in the current target")
	cmd.Arg(&c.Services).Optional().Help("Limit the operation to these services")
}

// Run restarts containers without creating services or changing the Compose model.
func (c *RestartCmd) Run(ctx context.Context) error {
	return runLocalCompose(ctx, "restart", nil, c.Services)
}

// runLocalCompose retains the configured Compose project after profiles are cleared,
// matching teardown so existing containers remain manageable.
func runLocalCompose(ctx context.Context, operation string, options, services []string) error {
	for _, service := range services {
		if !validDevStatusIdentifier(service, 256) || strings.HasPrefix(service, "-") {
			return fmt.Errorf("invalid Compose service %q", service)
		}
	}
	config, err := project.LoadProjectConfig()
	if err != nil {
		return err
	}
	useLegacy := installedDevComposeUsesLegacy()
	selected, found, supported := selectDevStatusComposeCommand(resolveDevComposeTasks(config.Dev.Pre, useLegacy))
	if !found && config.Render.Components.Docker {
		selected, found, supported = selectDevStatusComposeCommand(resolveDevComposeTasks([]project.DevTask{
			{Name: "Run Docker Compose", Cmd: dockerComposeUpDevCommand(config.Render.Components)},
		}, useLegacy))
	}
	if !supported {
		return fmt.Errorf("custom Compose startup task cannot be used for %s; run your configured Compose command directly", operation)
	}
	if !found {
		// Never let a successful machine-readable query look like a container ID.
		if operation == "ps" && (slices.Contains(options, "--quiet") || slices.Contains(options, "--format=json")) {
			if !slices.Contains(options, "--quiet") {
				fmt.Println("[]")
			}
			return nil
		}
		console.Infof("No development Compose services selected")
		return nil
	}
	args := []string{"--profile", "*", operation}
	if selected.executable == "docker" {
		args = append([]string{"compose"}, args...)
	}
	args = append(args, options...)
	args = append(args, services...)
	process := exec.CommandContext(ctx, selected.executable, args...)
	process.Stdin, process.Stdout, process.Stderr = os.Stdin, os.Stdout, os.Stderr
	err = process.Run()
	if code, ok := build.ProcessExitCode(err); ok {
		return build.ChildExitError{Code: code, Err: err}
	}
	return err
}
