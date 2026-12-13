package forj

import (
	"fmt"

	"goforj.dev/command"
	"goforj.dev/internal/logger"
	"goforj.dev/internal/scenarios"
)

// ScenarioListCmd lists known executable scenario specs.
type ScenarioListCmd struct {
	SpecDir string
}

// Define keeps scenario catalog tooling available to maintainers without adding it to normal command discovery.
func (c *ScenarioListCmd) Define(cmd *command.Command) {
	cmd.Name("scenario:list")
	cmd.Summary("List executable scenario specs (maintainer)")
	cmd.Hidden()
	cmd.Flag(&c.SpecDir).Help("Directory containing scenario specs")
}

// NewScenarioListCmd constructs the maintainer command without requiring runtime dependencies.
func NewScenarioListCmd() *ScenarioListCmd {
	return &ScenarioListCmd{}
}

// Run prints the validated scenario catalog in a shell-friendly form.
func (c *ScenarioListCmd) Run() error {
	specs, err := scenarios.List(c.SpecDir)
	if err != nil {
		return err
	}
	for _, spec := range specs {
		if _, err := fmt.Printf("%s\t%s\n", spec.ID, spec.Title); err != nil {
			return fmt.Errorf("write scenario catalog: %w", err)
		}
	}
	return nil
}

// ScenarioGenerateCmd generates scenario markdown from executable specs.
type ScenarioGenerateCmd struct {
	SpecDir string
	OutDir  string
	Check   bool
	All     bool
	IDs     []string
}

// Define keeps scenario generation out of the user-facing command surface.
func (c *ScenarioGenerateCmd) Define(cmd *command.Command) {
	cmd.Name("scenario:generate")
	cmd.Summary("Generate scenario docs from executable specs (maintainer)")
	cmd.Hidden()
	cmd.Flag(&c.SpecDir).Help("Directory containing scenario specs")
	cmd.Flag(&c.OutDir).Help("Directory to write generated scenario markdown").Default("../goforj-docs/docs/scenarios")
	cmd.Flag(&c.Check).Help("Fail if generated markdown differs from files on disk")
	cmd.Flag(&c.All).Help("Generate all scenarios")
	cmd.Arg(&c.IDs).Optional().Help("Scenario IDs to generate")
}

// NewScenarioGenerateCmd constructs the maintainer command with CLI-provided generation options.
func NewScenarioGenerateCmd() *ScenarioGenerateCmd {
	return &ScenarioGenerateCmd{}
}

// Run projects executable scenario specs into their public documentation pages.
func (c *ScenarioGenerateCmd) Run() error {
	return scenarios.Generate(scenarios.GenerateOptions{
		SpecDir: c.SpecDir,
		OutDir:  c.OutDir,
		Check:   c.Check,
		All:     c.All,
		IDs:     c.IDs,
	})
}

// ScenarioTestCmd validates executable scenario specs against a rendered app.
type ScenarioTestCmd struct {
	logger *logger.AppLogger

	SpecDir string
	WorkDir string
	Keep    bool
	All     bool
	IDs     []string
}

// Define keeps executable documentation validation out of normal App workflows.
func (c *ScenarioTestCmd) Define(cmd *command.Command) {
	cmd.Name("scenario:test")
	cmd.Summary("Validate executable scenario specs (maintainer)")
	cmd.Hidden()
	cmd.Flag(&c.SpecDir).Help("Directory containing scenario specs")
	cmd.Flag(&c.WorkDir).Help("Directory for scenario temp apps")
	cmd.Flag(&c.Keep).Help("Keep generated scenario work directories")
	cmd.Flag(&c.All).Help("Test all scenarios")
	cmd.Arg(&c.IDs).Optional().Help("Scenario IDs to test")
}

// NewScenarioTestCmd requires the logger used to preserve subprocess diagnostics when a scenario fails.
func NewScenarioTestCmd(logger *logger.AppLogger) *ScenarioTestCmd {
	return &ScenarioTestCmd{logger: logger}
}

// Run validates selected scenarios against fresh rendered Apps.
func (c *ScenarioTestCmd) Run() error {
	return scenarios.Validate(scenarios.ValidateOptions{
		Logger:  c.logger,
		SpecDir: c.SpecDir,
		WorkDir: c.WorkDir,
		Keep:    c.Keep,
		All:     c.All,
		IDs:     c.IDs,
	})
}
