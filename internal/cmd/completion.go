package cmd

import (
	_ "embed"
	"fmt"
)

// CompletionCmd emits shell configuration only on explicit request.
type CompletionCmd struct {
	Shell string `arg:"" enum:"bash,zsh" help:"Shell to configure (bash or zsh)"`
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
