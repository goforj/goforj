package forj

import (
	"os"

	"goforj.dev/command"
	"goforj.dev/internal/rendercheck"
)

// TestRendersCmd exposes generated-project render coverage through the framework CLI.
type TestRendersCmd struct {
	// Profile selects the render coverage strategy.
	Profile string

	// Full runs the exhaustive core matrix plus sentinel combinations. Prefer --profile=full for new usage.
	Full bool

	// RunTests executes rendered Go test packages after render/build validation.
	RunTests bool

	// List prints the selected combinations without rendering them.
	List bool
}

// Signature exposes the render matrix command for framework validation.
func (c *TestRendersCmd) Signature(spec *command.Command) {
	spec.Define("test:renders", "Runs all combinations of project configurations to test rendering")
	spec.Hidden()
	spec.Flag(&c.Profile).Help("Render profile to run").In("smoke", "pr", "full").Default("pr")
	spec.Flag(&c.Full).Help("Run the full component matrix")
	spec.Flag(&c.RunTests).Help("Run rendered Go test packages after render/build").Short('t')
	spec.Flag(&c.List).Help("List selected render combinations without running them")
}

// NewTestRendersCmd creates a render matrix command within the shared command graph.
func NewTestRendersCmd() *TestRendersCmd {
	return &TestRendersCmd{}
}

// Run keeps command parsing at the CLI boundary while render validation remains independently testable.
func (cmd *TestRendersCmd) Run() error {
	suite, err := rendercheck.NewSuite(cmd.Profile, cmd.Full)
	if err != nil {
		return err
	}
	if cmd.List {
		return suite.List(os.Stdout)
	}
	return suite.Run(cmd.RunTests)
}
