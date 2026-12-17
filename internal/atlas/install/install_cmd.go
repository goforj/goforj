package install

import (
	"context"
	"fmt"

	"goforj.dev/command"
)

// InstallCmd installs local agent integration files for a GoForj project.
type InstallCmd struct {
	Global        bool
	NoGlobal      bool
	Remove        bool
	Agent         []string
	AllAgents     bool
	Guidelines    *bool
	Skills        *bool
	MCP           *bool
	NoInteraction bool
	DryRun        bool
}

// Define declares the command metadata for InstallCmd.
func (c *InstallCmd) Define(cmd *command.Command) {
	cmd.Name("atlas:install").Summary("Install Atlas agent integration")
	cmd.Flag(&c.Global).Help("Manage only user-wide discovery and MCP routing for selected agents")
	cmd.Flag(&c.NoGlobal).Help("Skip automatic setup of user-wide agent discovery and MCP registration")
	cmd.Flag(&c.Remove).Help("Remove discovery and the router with --global")
	cmd.Flag(&c.Agent).Help("Agent to install. Repeatable. Supported: codex, claude, copilot, gemini, opencode")
	cmd.Flag(&c.AllAgents).Help("Install all supported agents")
	cmd.Flag(&c.Guidelines).Help("Install generated guideline files")
	cmd.Flag(&c.Skills).Help("Install generated skill or instruction files")
	cmd.Flag(&c.MCP).Help("Install MCP configuration")
	cmd.Flag(&c.NoInteraction).Help("Run without interactive prompts")
	cmd.Flag(&c.DryRun).Help("Show files that would be written without making changes")
}

// Run executes the Atlas install workflow.
func (c *InstallCmd) Run() error {
	if c.Remove && !c.Global {
		return fmt.Errorf("--remove requires --global")
	}
	if c.Global {
		action := discoveryInstall
		if c.Remove {
			action = discoveryRemove
		}
		return runDiscovery(action, c.DryRun, c.Agent, c.AllAgents, c.NoGlobal || c.Guidelines != nil || c.Skills != nil || c.MCP != nil, true)
	}
	result, err := NewInstaller().Install(context.Background(), Options{
		Root:       ".",
		Agents:     c.Agent,
		AllAgents:  c.AllAgents,
		Guidelines: c.Guidelines,
		Skills:     c.Skills,
		MCP:        c.MCP,
		DryRun:     c.DryRun,
	})
	if err != nil {
		return err
	}
	if !c.NoGlobal {
		InstallDiscovery(result.Agents, c.DryRun, result.MCP)
	}
	if c.DryRun {
		printResult("Would install Atlas", result)
		return nil
	}
	printResult("Installed Atlas", result)
	printActivationHint(result)
	return nil
}
