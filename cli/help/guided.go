package help

import (
	"fmt"
	"io"
	"strings"

	"goforj.dev/command"
)

// renderGuidedFormatter puts examples first for CLIs where discovery matters more than command density.
func renderGuidedFormatter(out io.Writer, node *command.Help) {
	maintainerHelp := maintainerHelpEnabled()
	if node.Path != node.Name {
		PrintGuidedCommandHelp(out, node)
		return
	}
	printGuidedRootHelp(out, node.Summary, node, maintainerHelp)
}

// printGuidedRootHelp leads with examples so first-time users can copy a valid command immediately.
func printGuidedRootHelp(out io.Writer, modelHelp string, node *command.Help, maintainerHelp bool) {
	name := strings.TrimSpace(node.Name)
	if name != "" {
		fmt.Fprintln(out, sectionHeader(name))
	}
	if help := strings.TrimSpace(modelHelp); help != "" {
		fmt.Fprintln(out, helpDescription(firstHelpLine(help)))
	}

	renderGuidedExamples(out, node)

	if name != "" {
		fmt.Fprintln(out)
		fmt.Fprintln(out, categoryHeader("Usage"))
		fmt.Fprintf(out, "  %s %s\n", helpCommand(name), helpDescription("<command> [flags]"))
	}

	commands := visibleCommandChildren(node, maintainerHelp)
	if len(commands) > 0 {
		fmt.Fprintln(out)
		fmt.Fprintln(out, categoryHeader("Common commands"))
		renderAlignedCommands(out, commands, maxCommandLen(commands), "  ")
	}

	fmt.Fprintln(out)
	fmt.Fprintln(out, categoryHeader("Flags"))
	renderHelpRows(out, []helpRow{{name: "-h, --help", help: "Show help"}}, "  ")

	fmt.Fprintln(out)
	fmt.Fprintln(out, categoryHeader("Learn more"))
	if name != "" {
		fmt.Fprintf(out, "  %s\n", helpDescription(name+" <command> --help"))
	}
}

// PrintGuidedCommandHelp renders examples-first command help.
func PrintGuidedCommandHelp(out io.Writer, node *command.Help) {
	fmt.Fprintln(out, sectionHeader(node.Path))
	if help := strings.TrimSpace(node.Summary); help != "" {
		fmt.Fprintln(out, helpDescription(help))
	}

	renderGuidedExamples(out, node)

	fmt.Fprintln(out)
	fmt.Fprintln(out, categoryHeader("Usage"))
	fmt.Fprintf(out, "  %s\n", helpCommand(commandUsage(node)))

	if rows := argumentRows(node.Args); len(rows) > 0 {
		fmt.Fprintln(out)
		fmt.Fprintln(out, categoryHeader("Arguments"))
		renderHelpRows(out, rows, "  ")
	}

	fmt.Fprintln(out)
	fmt.Fprintln(out, categoryHeader("Flags"))
	renderHelpRows(out, withHelpRow(flagRows(node)), "  ")
}

// withHelpRow ensures the guided layout always exposes the universal help affordance.
func withHelpRow(rows []helpRow) []helpRow {
	for _, row := range rows {
		if strings.Contains(row.name, "--help") {
			return rows
		}
	}
	return append(rows, helpRow{name: "-h, --help", help: "Show help"})
}

// commandUsage builds a stable usage line from command metadata instead of duplicating signatures by hand.
func commandUsage(node *command.Help) string {
	var parts []string
	path := strings.TrimSpace(node.Path)
	if path != "" {
		parts = append(parts, path)
	}
	for _, positional := range node.Args {
		if positional.Hidden {
			continue
		}
		arg := "<" + positional.Name + ">"
		if positional.Variadic {
			arg += "..."
		}
		if !positional.Required {
			arg = "[" + arg + "]"
		}
		parts = append(parts, arg)
	}
	hasVisibleFlags := false
	for _, flag := range node.Flags {
		if !flag.Hidden {
			hasVisibleFlags = true
			break
		}
	}
	if hasVisibleFlags {
		parts = append(parts, "[flags]")
	}
	return strings.Join(parts, " ")
}

// renderGuidedExamples prefers typed examples while retaining existing help text.
func renderGuidedExamples(out io.Writer, node *command.Help) {
	examples := examplesFromDetail(node.Description)
	if detail := strings.TrimSpace(node.Description); detail != "" && len(examples) == 0 {
		fmt.Fprintln(out)
		renderCommandDetail(out, detail)
	}
	if len(node.Examples) > 0 {
		renderDeclaredExamples(out, node)
	} else if len(examples) > 0 {
		fmt.Fprintln(out)
		fmt.Fprintln(out, categoryHeader("Examples"))
		renderExamples(out, examples)
	}
}

// renderExamples keeps copied examples visually distinct from surrounding prose.
func renderExamples(out io.Writer, examples []string) {
	for _, example := range examples {
		example = strings.TrimSpace(example)
		if example == "" {
			continue
		}
		fmt.Fprintf(out, "  %s\n", helpCommand(example))
	}
}

// examplesFromDetail reuses help detail text as the single source for examples.
func examplesFromDetail(detail string) []string {
	var examples []string
	inExamples := false
	for _, line := range strings.Split(detail, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			if inExamples && len(examples) > 0 {
				break
			}
			continue
		}
		if strings.EqualFold(strings.TrimSuffix(trimmed, ":"), "examples") {
			inExamples = true
			continue
		}
		if !inExamples {
			continue
		}
		if strings.HasSuffix(trimmed, ":") {
			break
		}
		examples = append(examples, strings.TrimPrefix(trimmed, "$ "))
	}
	return examples
}
