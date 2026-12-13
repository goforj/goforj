package cmd

import (
	"goforj.dev/command"
	"goforj.dev/internal/logger"
)

// HelloWorldCmd is a test command.
type HelloWorldCmd struct {
	logger *logger.AppLogger
}

// NewHelloWorldCmd creates a new HelloWorldCmd.
func NewHelloWorldCmd(logger *logger.AppLogger) *HelloWorldCmd {
	return &HelloWorldCmd{
		logger: logger,
	}
}

// Run executes the command.
func (c *HelloWorldCmd) Run() error {
	c.logger.Info().Msg("Hello world!")

	return nil
}

// Signature hides the smoke command from regular help.
func (c *HelloWorldCmd) Signature(cmd *command.Command) {
	cmd.Define("hello:world", "Hello world command")
	cmd.Hidden()
}
