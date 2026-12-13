package help

import (
	"io"

	"goforj.dev/command"
)

const (
	// formatFramework keeps formatter string comparisons aligned with project.HelpFormatFramework.
	formatFramework = "framework"
	// formatExternalCLI keeps formatter string comparisons aligned with project.HelpFormatExternalCLI.
	formatExternalCLI = "external_cli"
	// formatGuided keeps formatter string comparisons aligned with project.HelpFormatGuided.
	formatGuided = "guided"
)

// FrameworkFormatter renders framework-oriented help.
func FrameworkFormatter(w io.Writer, h command.Help) error {
	renderFrameworkFormatter(w, &h)
	return nil
}

// ExternalCLIFormatter renders compact help for user-facing CLI binaries.
func ExternalCLIFormatter(w io.Writer, h command.Help) error {
	renderExternalCLIFormatter(w, &h)
	return nil
}

// GuidedFormatter renders examples-first help for human-friendly CLI binaries.
func GuidedFormatter(w io.Writer, h command.Help) error {
	renderGuidedFormatter(w, &h)
	return nil
}
