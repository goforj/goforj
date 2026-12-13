package install

import (
	"context"

	"goforj.dev/command"
)

// InstallCmd installs local agent integration files for a GoForj project.
type InstallCmd struct {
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
	cmd.Name("atlas:install")
	cmd.Summary("Install Atlas agent integration")
	cmd.Flag(&c.Agent).Help("Agent to install. Repeatable. Supported: codex, claude, copilot, gemini")
	cmd.Flag(&c.AllAgents).Help("Install all supported agents")
	cmd.Flag(&c.Guidelines).Help("Install generated guideline files")
	cmd.Flag(&c.Skills).Help("Install generated skill or instruction files")
	cmd.Flag(&c.MCP).Help("Install MCP configuration")
	cmd.Flag(&c.NoInteraction).Help("Run without interactive prompts")
	cmd.Flag(&c.DryRun).Help("Show files that would be written without changing the project")
}

// Run executes the Atlas install workflow.
func (c *InstallCmd) Run() error {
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
	if c.DryRun {
		printResult("Would install Atlas", result)
		return nil
	}
	printResult("Installed Atlas", result)
	printActivationHint(result)
	return nil
}
