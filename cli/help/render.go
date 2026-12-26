package help

import (
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"goforj.dev/command"
	"goforj.dev/console"
	"goforj.dev/str/v3"
)

// sectionHeader centralizes section styling so all formatter variants stay visually consistent.
func sectionHeader(title string) string {
	return console.Colorize(console.StyleBold, title)
}

// categoryHeader shares the section treatment for command groups and usage headings.
func categoryHeader(category string) string {
	return console.Colorize(console.StyleBold, category)
}

// helpIdentifier gives arguments and flags a distinct treatment from prose.
func helpIdentifier(value string) string {
	return console.Colorize(console.ColorCyan, value)
}

// helpCommand highlights copyable command text across all formatter variants.
func helpCommand(value string) string {
	return console.Colorize(console.ColorCyan, value)
}

// helpDescription mutes explanatory text so command names remain the visual anchor.
func helpDescription(value string) string {
	return console.Colorize(console.ColorGray, value)
}

// maintainerHelpEnabled exposes hidden diagnostic commands only in explicit framework-development contexts.
func maintainerHelpEnabled() bool {
	v := str.Of(os.Getenv("FORJ_DEV")).TrimSpace().ToLower().String()
	if v == "1" || v == "true" || v == "yes" || v == "on" {
		return true
	}
	for _, arg := range os.Args[1:] {
		if arg == "--dev" || arg == "--dev=true" || arg == "--x" || arg == "--x=true" || arg == "-x" {
			return true
		}
	}
	return false
}

// commandVisibleInHelp keeps internal test and scenario commands out of normal user help.
func commandVisibleInHelp(child *command.Help, maintainerHelp bool) bool {
	if child == nil {
		return false
	}
	if !child.Hidden {
		return true
	}
	return maintainerHelp && (strings.HasPrefix(child.Name, "test:") || strings.HasPrefix(child.Name, "scenario:"))
}

// helpRow carries already-derived command metadata through the shared table renderer.
type helpRow struct {
	name string
	help string
}

// PrintCommandHelp renders detailed help for a single command node.
func PrintCommandHelp(out io.Writer, node *command.Help) {
	fmt.Fprintln(out)
	fmt.Fprintln(out, sectionHeader(console.Wrap(node.Summary, console.Width())))
	rows := append(argumentRows(node.Args), flagRows(node)...)
	detail := strings.TrimSpace(node.Description)
	// Keep an explicit usage block visible on the first screen of flag-heavy commands.
	if strings.HasPrefix(detail, "Usage\n") {
		usage, rest, _ := strings.Cut(detail, "\n\n")
		fmt.Fprintln(out)
		renderCommandDetail(out, usage)
		if len(rows) > 0 {
			fmt.Fprintln(out)
			fmt.Fprintln(out, categoryHeader("Options"))
		}
		detail = strings.TrimSpace(rest)
	}
	renderHelpRows(out, rows, "  ")
	if detail != "" {
		fmt.Fprintln(out)
		renderCommandDetail(out, detail)
	}
	renderDeclaredExamples(out, node)
	fmt.Fprintln(out)
}

// argumentRows keeps private arguments out of all three help layouts.
func argumentRows(args []command.Input) []helpRow {
	rows := make([]helpRow, 0, len(args))
	for _, arg := range args {
		if !arg.Hidden {
			rows = append(rows, helpRow{name: arg.Name, help: inputHelp(arg)})
		}
	}
	return rows
}

// flagRows omits global switches from command-specific help.
func flagRows(node *command.Help) []helpRow {
	rows := make([]helpRow, 0, len(node.Flags))
	for _, flag := range node.Flags {
		if flag.Hidden || (node.Path != node.Name && (flag.Name == "help" || flag.Name == "version")) {
			continue
		}
		name := "--" + flag.Name
		if flag.Short != 0 {
			name = fmt.Sprintf("-%c, %s", flag.Short, name)
		}
		rows = append(rows, helpRow{name: name, help: inputHelp(flag)})
	}
	return rows
}

// renderHelpRows aligns metadata columns so mixed short and long flags remain easy to scan.
func renderHelpRows(out io.Writer, rows []helpRow, indent string) {
	maxLen := 0
	for _, row := range rows {
		maxLen = max(maxLen, console.VisibleWidth(row.name))
	}
	width := console.Width()
	column := console.VisibleWidth(indent) + maxLen + 2
	for _, row := range rows {
		label := indent + helpIdentifier(row.name)
		if row.help == "" {
			fmt.Fprintln(out, label)
			continue
		}
		left := column
		if width-column < 20 {
			fmt.Fprintln(out, label)
			label = ""
			left = console.VisibleWidth(indent) + 2
		}
		description := console.Wrap(row.help, max(1, width-left))
		for _, line := range strings.Split(description, "\n") {
			fmt.Fprintln(out, console.PadRight(label, left)+helpDescription(line))
			label = ""
		}
	}
}

// renderCommandDetail styles known sections while preserving user-authored help text.
func renderCommandDetail(out io.Writer, detail string) {
	for _, line := range strings.Split(detail, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.EqualFold(strings.TrimSuffix(trimmed, ":"), "examples") {
			fmt.Fprintln(out, console.Colorize(console.StyleBold, trimmed))
			continue
		}
		fmt.Fprintln(out, line)
	}
}

// renderAlignedCommands normalizes command-list spacing across root help layouts.
func renderAlignedCommands(out io.Writer, cmds []*command.Help, maxLen int, indent string) {
	sortCommands(cmds)
	for _, cmd := range cmds {
		spacing := strings.Repeat(" ", maxLen-len(cmd.Name)+2)
		fmt.Fprintf(out, "%s%s%s%s\n", indent, helpCommand(cmd.Name), spacing, helpDescription(cmd.Summary))
	}
}

// sortCommands makes generated help deterministic across map and registration order changes.
func sortCommands(cmds []*command.Help) {
	sort.Slice(cmds, func(i, j int) bool {
		return cmds[i].Name < cmds[j].Name
	})
}

// sortedKeys keeps framework command categories stable between runs.
func sortedKeys(m map[string][]*command.Help) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// maxCommandLen lets root and command-specific tables share one alignment calculation.
func maxCommandLen(groups ...interface{}) int {
	maxLen := 0
	for _, group := range groups {
		switch v := group.(type) {
		case []*command.Help:
			for _, cmd := range v {
				if l := len(cmd.Name); l > maxLen {
					maxLen = l
				}
			}
		case map[string][]*command.Help:
			for _, cmds := range v {
				for _, cmd := range cmds {
					if l := len(cmd.Name); l > maxLen {
						maxLen = l
					}
				}
			}
		}
	}
	return maxLen
}

// inputHelp keeps explicit guidance and adds the allowed values when safe to display.
func inputHelp(input command.Input) string {
	if input.Sensitive || len(input.Choices) == 0 {
		return input.Help
	}
	return strings.TrimSpace(input.Help + "  [" + strings.Join(input.Choices, ", ") + "]")
}

// renderDeclaredExamples preserves the author's order and keeps each command copyable.
func renderDeclaredExamples(out io.Writer, node *command.Help) {
	if len(node.Examples) == 0 {
		return
	}
	fmt.Fprintln(out)
	fmt.Fprintln(out, categoryHeader("Examples"))
	for _, example := range node.Examples {
		if example.Description != "" {
			fmt.Fprintln(out, "  "+helpDescription(example.Description))
		}
		fmt.Fprintln(out, "  "+helpCommand(example.Command))
	}
}
