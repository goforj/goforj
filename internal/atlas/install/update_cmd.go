package install

import (
	"context"

	"goforj.dev/command"
)

// UpdateCmd refreshes previously installed Atlas integration files.
type UpdateCmd struct {
	Agent         []string
	AllAgents     bool
	Discover      bool
	Guidelines    *bool
	Skills        *bool
	MCP           *bool
	NoInteraction bool
	DryRun        bool
}

// Define declares the command metadata for UpdateCmd.
func (c *UpdateCmd) Define(cmd *command.Command) {
	cmd.Name("atlas:update")
	cmd.Summary("Update Atlas agent integration")
	cmd.Flag(&c.Agent).Help("Agent to update. Repeatable. Supported: codex, claude, copilot, gemini")
	cmd.Flag(&c.AllAgents).Help("Update all supported agents")
	cmd.Flag(&c.Discover).Help("Re-detect the preferred local agent and update the committed selection")
	cmd.Flag(&c.Guidelines).Help("Update generated guideline files")
	cmd.Flag(&c.Skills).Help("Update generated skill or instruction files")
	cmd.Flag(&c.MCP).Help("Update MCP configuration")
	cmd.Flag(&c.NoInteraction).Help("Run without interactive prompts")
	cmd.Flag(&c.DryRun).Help("Show files that would be written without changing the project")
}

// Run executes the Atlas update workflow.
func (c *UpdateCmd) Run() error {
	ctx := context.Background()
	result, err := NewInstaller().Update(ctx, Options{
		Root:       ".",
		Agents:     c.Agent,
		AllAgents:  c.AllAgents,
		Discover:   c.Discover,
		Guidelines: c.Guidelines,
		Skills:     c.Skills,
		MCP:        c.MCP,
		DryRun:     c.DryRun,
	})
	if err != nil {
		return err
	}
	if c.DryRun {
		printResult("Would update Atlas", result)
		return nil
	}
	printResult("Updated Atlas", result)
	printActivationHint(result)
	return nil
}
