package help

import (
	"fmt"
	"io"
	"strings"

	"goforj.dev/command"
	"goforj.dev/str/v3"
)

// renderFrameworkFormatter preserves the app-operation grouping expected by framework CLIs.
func renderFrameworkFormatter(out io.Writer, node *command.Help) {
	maintainerHelp := maintainerHelpEnabled()
	if node.Path != node.Name {
		PrintCommandHelp(out, node)
		return
	}

	printRootHelpHeader(out, node.Summary, node.Name)

	sections := make(map[string][]*command.Help)
	for i := range node.Commands {
		child := &node.Commands[i]
		if !commandVisibleInHelp(child, maintainerHelp) {
			continue
		}
		section := commandNamespace(child)
		sections[section] = append(sections[section], child)
	}

	maxLen := maxCommandLen(sections)
	for _, section := range sortedKeys(sections) {
		fmt.Fprintln(out, categoryHeader(section))
		renderAlignedCommands(out, sections[section], maxLen, "  ")
	}
}

// printRootHelpHeader keeps custom help text authoritative when commands provide it.
func printRootHelpHeader(out io.Writer, modelHelp string, modelName string) {
	if help := strings.TrimSpace(modelHelp); help != "" {
		for index, line := range strings.Split(help, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			if index == 0 {
				fmt.Fprintln(out, sectionHeader(line))
				continue
			}
			fmt.Fprintln(out, helpDescription(line))
		}
		fmt.Fprintln(out)
		return
	}
	if name := strings.TrimSpace(modelName); name != "" {
		fmt.Fprintln(out, sectionHeader(name))
		fmt.Fprintln(out)
	}
}

// commandNamespace groups category-style commands without requiring every command to set a group tag.
func commandNamespace(child *command.Help) string {
	if child == nil {
		return "app"
	}
	{
		if group := str.Of(child.Group).TrimSpace().String(); group != "" {
			return group
		}
	}
	name := strings.TrimSpace(child.Name)
	if name == "migrate" {
		return "migrate"
	}
	if prefix, _, ok := strings.Cut(name, ":"); ok && prefix != "" {
		return prefix
	}
	return "app"
}
