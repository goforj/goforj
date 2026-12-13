package cmd

import (
	_ "embed"
	"fmt"

	"goforj.dev/command"
)

// CompletionCmd emits shell configuration only on explicit request.
type CompletionCmd struct {
	Shell string
}

// Help gives a session-only installation command for each supported shell.
func (*CompletionCmd) Help() string {
	return "Examples:\n  source /dev/stdin <<< \"$(forj completion bash)\"\n  source <(forj completion zsh)"
}

//go:embed completion.bash
var bashCompletion string

//go:embed completion.zsh
var zshCompletion string

// Run writes only the script so shells can source stdout directly.
func (c *CompletionCmd) Run() error {
	script := bashCompletion
	if c.Shell == "zsh" {
		script = zshCompletion
	}
	_, err := fmt.Print(script)
	return err
}

// Define limits completion output to the supported shells.
func (c *CompletionCmd) Define(cmd *command.Command) {
	cmd.Name("completion")
	cmd.Summary("Generate shell completions for Bash or Zsh")
	cmd.Description(c.Help())
	cmd.Arg(&c.Shell).In("bash", "zsh").Help("Shell to configure (bash or zsh)")
}
