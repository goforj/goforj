package cmd

import "goforj.dev/internal/forj"

// RootCmd is the root command for the application.
type RootCmd struct {
	RootCmd forj.RootCmd `kong:"embed"`

	CompletionCmd CompletionCmd `cmd:"" name:"completion" help:"Generate shell completions for Bash or Zsh"`
	HelloWorldCmd HelloWorldCmd `cmd:"" name:"hello:world" help:"Hello world command" hidden:""`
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
