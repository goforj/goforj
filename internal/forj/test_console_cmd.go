package forj

import (
	"fmt"

	"goforj.dev/command"
	"goforj.dev/console"
)

// TestConsoleCmd prints semantic console output samples.
type TestConsoleCmd struct{}

// Define declares the command-line contract used for registration.
func (c *TestConsoleCmd) Define(cmd *command.Command) {
	cmd.Name("test:console")
	cmd.Summary("Print semantic console output samples")
	cmd.Hidden()
}

// NewTestConsoleCmd creates a new TestConsoleCmd.
func NewTestConsoleCmd() *TestConsoleCmd {
	return &TestConsoleCmd{}
}

// Run prints all console marks and sample messages.
func (cmd *TestConsoleCmd) Run() error {
	fmt.Printf("Marks: %s %s %s %s %s %s\n",
		console.ActionMark(),
		console.InfoMark(),
		console.SuccessMark(),
		console.WarnMark(),
		console.ErrorMark(),
		console.DebugMark(),
	)

	console.Actionf("Running action example")
	console.Infof("Informational output")
	console.Successf("Success output")
	console.Warnf("Warning output")
	console.Errorf("Error output")
	console.Debugf("Debug output (set FORJ_DEBUG=1 to see this)")
	return nil
}
