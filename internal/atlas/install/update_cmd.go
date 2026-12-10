package install

import "context"

// UpdateCmd refreshes previously installed Atlas integration files.
type UpdateCmd struct {
	Agent         []string `help:"Agent to update. Repeatable. Supported: codex, claude, copilot, gemini"`
	AllAgents     bool     `help:"Update all supported agents"`
	Discover      bool     `help:"Re-detect the preferred local agent and update the committed selection"`
	Guidelines    *bool    `help:"Update generated guideline files"`
	Skills        *bool    `help:"Update generated skill or instruction files"`
	MCP           *bool    `help:"Update MCP configuration"`
	NoInteraction bool     `name:"no-interaction" help:"Run without interactive prompts"`
	DryRun        bool     `name:"dry-run" help:"Show files that would be written without changing the project"`
}

// Signature returns the Kong metadata for UpdateCmd.
func (*UpdateCmd) Signature() string {
	return `name:"atlas:update" help:"Update Atlas agent integration"`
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
