// Package clioutput formats launcher diagnostics.
package clioutput

import (
	"fmt"
	"strings"
)

// commandError keeps parser exit codes and errors.As available to the launcher.
type commandError struct {
	cause   error
	message string
}

// Error distinguishes an unknown command from an invalid argument to a known command.
func (e commandError) Error() string { return e.message }

// Unwrap exposes the original parser error.
func (e commandError) Unwrap() error { return e.cause }

// CommandError separates a suggested command from the invalid input. An App
// only needs launcher candidates when its own parser has no suggestion.
func CommandError(command string, err error, nativeNames string) error {
	message := err.Error()
	if strings.ContainsAny(message, "\r\n") {
		return err
	}
	text, suggestion, found := strings.Cut(message, ", did you mean ")
	name, ok := strings.CutPrefix(text, "unexpected argument ")
	if !ok {
		if text != fmt.Sprintf("unknown command %q", command) {
			return err
		}
		name = command
	}
	if name == "" || name != command || strings.ContainsAny(name, " \t") {
		return err
	}
	result := fmt.Sprintf("Unknown command %q", name)
	if found {
		result += "\nDid you mean " + suggestion
	} else if match := missingLetter(name, nativeNames); match != "" {
		result += fmt.Sprintf("\nDid you mean %q?", match)
	}
	return commandError{err, result}
}

// missingLetter limits fallback suggestions to one unambiguous omission in an ASCII launcher command.
func missingLetter(name, names string) string {
	match := ""
	for candidate := range strings.SplitSeq(names, ",") {
		if len(candidate) != len(name)+1 {
			continue
		}
		i := 0
		for i < len(name) && name[i] == candidate[i] {
			i++
		}
		if name[i:] != candidate[i+1:] {
			continue
		}
		if match != "" && match != candidate {
			return ""
		}
		match = candidate
	}
	return match
}

// ShellQuote returns a POSIX single-quoted shell literal.
func ShellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

// IsRootHelp reports whether args request the root help screen.
func IsRootHelp(args []string) bool {
	return len(args) == 0 || len(args) == 1 && (args[0] == "--help" || args[0] == "-h" || args[0] == "help")
}
