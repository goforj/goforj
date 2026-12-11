// Package clihelp provides compatibility with the original GoForj help import path.
//
// Deprecated: Use goforj.dev/cli/help.
package clihelp

import (
	"io"

	"github.com/alecthomas/kong"
	"goforj.dev/cli/help"
)

// FrameworkFormatter renders framework-oriented Kong help.
func FrameworkFormatter(options kong.HelpOptions, ctx *kong.Context) error {
	return help.FrameworkFormatter(options, ctx)
}

// ExternalCLIFormatter renders compact help for user-facing CLI binaries.
func ExternalCLIFormatter(options kong.HelpOptions, ctx *kong.Context) error {
	return help.ExternalCLIFormatter(options, ctx)
}

// GuidedFormatter renders examples-first help for human-friendly CLI binaries.
func GuidedFormatter(options kong.HelpOptions, ctx *kong.Context) error {
	return help.GuidedFormatter(options, ctx)
}

// PrintCommandHelp renders detailed help for a single command node.
func PrintCommandHelp(out io.Writer, node *kong.Node) {
	help.PrintCommandHelp(out, node)
}

// PrintExternalCLICommandHelp renders detailed command help with explicit usage and flags.
func PrintExternalCLICommandHelp(out io.Writer, node *kong.Node) {
	help.PrintExternalCLICommandHelp(out, node)
}

// PrintGuidedCommandHelp renders examples-first command help.
func PrintGuidedCommandHelp(out io.Writer, node *kong.Node) {
	help.PrintGuidedCommandHelp(out, node)
}

// CommandParseError adds the first command Help example to parse errors.
func CommandParseError(parser *kong.Kong, command string, err error) error {
	return help.CommandParseError(parser, command, err)
}

// FirstExampleFromDetail extracts the first entry under an Examples section.
func FirstExampleFromDetail(detail string) string {
	return help.FirstExampleFromDetail(detail)
}

// Preview renders one of the real help formatters against an example Kong command tree.
func Preview(format string) string {
	return help.Preview(format)
}
