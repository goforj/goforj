package cmd

import (
	"goforj.dev/command"
	"goforj.dev/internal/forj"
)

// RootCmd is the root command for the application.
type RootCmd struct {
	RootCmd forj.RootCmd

	CompletionCmd CompletionCmd
	HelloWorldCmd HelloWorldCmd
}

// NewRootCmd creates a new RootCmd with the given commands.
func NewRootCmd(
	goForgeRootCmd *forj.RootCmd,
	helloWorldCmd *HelloWorldCmd,
) *RootCmd {
	return &RootCmd{
		RootCmd:       *goForgeRootCmd,
		HelloWorldCmd: *helloWorldCmd,
	}
}

// CommandList exposes the wired command instances in declaration order.
func (r *RootCmd) CommandList() []command.Definition {
	list := r.RootCmd.CommandList()
	return append(list,
		&r.CompletionCmd,
		&r.HelloWorldCmd,
	)
}
