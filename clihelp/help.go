// Package clihelp provides compatibility with the original GoForj help import path.
//
// Deprecated: Use goforj.dev/cli/help.
package clihelp

import (
	"io"

	"goforj.dev/cli/help"
	"goforj.dev/command"
)

// FrameworkFormatter renders framework-oriented help.
func FrameworkFormatter(w io.Writer, h command.Help) error {
	return help.FrameworkFormatter(w, h)
}

// ExternalCLIFormatter renders compact help for user-facing CLI binaries.
func ExternalCLIFormatter(w io.Writer, h command.Help) error {
	return help.ExternalCLIFormatter(w, h)
}

// GuidedFormatter renders examples-first help for human-friendly CLI binaries.
func GuidedFormatter(w io.Writer, h command.Help) error {
	return help.GuidedFormatter(w, h)
}

// PrintCommandHelp renders detailed help for a single command node.
func PrintCommandHelp(out io.Writer, node *command.Help) {
	help.PrintCommandHelp(out, node)
}

// PrintExternalCLICommandHelp renders detailed command help with explicit usage and flags.
func PrintExternalCLICommandHelp(out io.Writer, node *command.Help) {
	help.PrintExternalCLICommandHelp(out, node)
}

// PrintGuidedCommandHelp renders examples-first command help.
func PrintGuidedCommandHelp(out io.Writer, node *command.Help) {
	help.PrintGuidedCommandHelp(out, node)
}

// CommandParseError adds the first command Help example to parse errors.
func CommandParseError(parser *command.Help, command string, err error) error {
	return help.CommandParseError(parser, command, err)
}

// FirstExampleFromDetail extracts the first entry under an Examples section.
func FirstExampleFromDetail(detail string) string {
	return help.FirstExampleFromDetail(detail)
}

// Preview renders one of the real help formatters against an example command tree.
func Preview(format string) string {
	return help.Preview(format)
}
