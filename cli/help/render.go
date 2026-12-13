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
	renderHelpRows(out, commandHelpRows(node), "  ")
	if detail := strings.TrimSpace(node.Description); detail != "" {
		fmt.Fprintln(out)
		renderCommandDetail(out, detail)
	}
	fmt.Fprintln(out)
}

// commandHelpRows filters hidden flags before any formatter renders detailed command help.
func commandHelpRows(node *command.Help) []helpRow {
	rows := make([]helpRow, 0, len(node.Args)+len(node.Flags))
	for _, pos := range node.Args {
		rows = append(rows, helpRow{name: pos.Name, help: pos.Help})
	}
	for _, flag := range node.Flags {
		if flag.Hidden || (node.Path != node.Name && (flag.Name == "help" || flag.Name == "version")) {
			continue
		}
		name := "--" + flag.Name
		if flag.Short != 0 {
			name = fmt.Sprintf("-%c, %s", flag.Short, name)
		}
		rows = append(rows, helpRow{name: name, help: flag.Help})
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
