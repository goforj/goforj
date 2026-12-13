package help

import (
	"fmt"
	"os"
	"strings"

	"goforj.dev/command"
	"goforj.dev/internal/clioutput"
)

// CommandParseError adds the first command Help example to parse errors.
func CommandParseError(parser *command.Help, command string, err error) error {
	if err == nil {
		return nil
	}
	example := commandExample(parser, command)
	if example == "" {
		return clioutput.CommandError(command, err, os.Getenv("FORJ_NATIVE_COMMAND_NAMES"))
	}
	return fmt.Errorf("%w\nexample: %s", err, example)
}

// commandExample extracts the first declared example so parse errors can offer a useful next attempt.
func commandExample(parser *command.Help, command string) string {
	if parser == nil || command == "" {
		return ""
	}
	node := findCommandNode(parser, command)
	if node == nil {
		return ""
	}
	if len(node.Examples) > 0 {
		return node.Examples[0].Command
	}
	return FirstExampleFromDetail(node.Description)
}

// findCommandNode walks nested commands because preboot command aliases can live below the root.
func findCommandNode(node *command.Help, command string) *command.Help {
	if node.Name == command || stringSliceContains(node.Aliases, command) {
		return node
	}
	for i := range node.Commands {
		child := &node.Commands[i]
		if child.Name == command || stringSliceContains(child.Aliases, command) {
			return child
		}
		if found := findCommandNode(child, command); found != nil {
			return found
		}
	}
	return nil
}

// FirstExampleFromDetail extracts the first entry under an Examples section.
func FirstExampleFromDetail(detail string) string {
	inExamples := false
	for _, line := range strings.Split(detail, "\n") {
		clean := strings.TrimSpace(line)
		if clean == "" {
			continue
		}
		if strings.EqualFold(strings.TrimSuffix(clean, ":"), "examples") {
			inExamples = true
			continue
		}
		if inExamples {
			return clean
		}
	}
	return ""
}

// stringSliceContains avoids pulling in a broader helper package for this tiny alias check.
func stringSliceContains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
