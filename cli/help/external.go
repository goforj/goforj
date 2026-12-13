package help

import (
	"fmt"
	"io"
	"strings"

	"goforj.dev/command"
)

// renderExternalCLIFormatter favors a compact command list for product-facing CLIs.
func renderExternalCLIFormatter(out io.Writer, node *command.Help) {
	maintainerHelp := maintainerHelpEnabled()
	if node.Path != node.Name {
		PrintExternalCLICommandHelp(out, node)
		return
	}
	printExternalCLIRootHelp(out, node.Summary, node, maintainerHelp)
}

// printExternalCLIRootHelp avoids framework categories when the binary is the product surface.
func printExternalCLIRootHelp(out io.Writer, modelHelp string, node *command.Help, maintainerHelp bool) {
	name := strings.TrimSpace(node.Name)
	if name != "" {
		fmt.Fprintln(out, sectionHeader(name))
	}
	if help := strings.TrimSpace(modelHelp); help != "" {
		fmt.Fprintln(out, helpDescription(firstHelpLine(help)))
	}
	if name != "" {
		fmt.Fprintln(out)
		fmt.Fprintln(out, categoryHeader("Usage"))
		fmt.Fprintf(out, "  %s %s\n", helpCommand(name), helpDescription("<command> [flags]"))
	}

	commands := visibleCommandChildren(node, maintainerHelp)
	if len(commands) > 0 {
		fmt.Fprintln(out)
		fmt.Fprintln(out, categoryHeader("Commands"))
		renderAlignedCommands(out, commands, maxCommandLen(commands), "  ")
	}

	fmt.Fprintln(out)
	fmt.Fprintln(out, helpDescription("Run \""+name+" <command> --help\" for command details."))
}

// PrintExternalCLICommandHelp renders detailed command help with explicit usage and flags.
func PrintExternalCLICommandHelp(out io.Writer, node *command.Help) {
	fmt.Fprintln(out, sectionHeader(node.Name))
	if help := strings.TrimSpace(node.Summary); help != "" {
		fmt.Fprintln(out, helpDescription(help))
	}
	fmt.Fprintln(out)
	fmt.Fprintln(out, categoryHeader("Usage"))
	fmt.Fprintf(out, "  %s\n", helpCommand(commandUsage(node)))

	if len(node.Args) > 0 {
		fmt.Fprintln(out)
		fmt.Fprintln(out, categoryHeader("Arguments"))
		renderExternalCLIPositionals(out, node.Args)
	}
	if rows := commandHelpRows(node); len(rows) > len(node.Args) {
		fmt.Fprintln(out)
		fmt.Fprintln(out, categoryHeader("Flags"))
		renderHelpRows(out, rows[len(node.Args):], "  ")
	}
	if detail := strings.TrimSpace(node.Description); detail != "" {
		fmt.Fprintln(out)
		renderCommandDetail(out, detail)
	}
}

// renderExternalCLIPositionals separates arguments from flags so command help scans like common Unix tools.
func renderExternalCLIPositionals(out io.Writer, positionals []command.Input) {
	rows := make([]helpRow, 0, len(positionals))
	for _, positional := range positionals {
		rows = append(rows, helpRow{name: positional.Name, help: positional.Help})
	}
	renderHelpRows(out, rows, "  ")
}

// visibleCommandChildren applies the same hidden-command policy before sorting root command lists.
func visibleCommandChildren(node *command.Help, maintainerHelp bool) []*command.Help {
	commands := make([]*command.Help, 0, len(node.Commands))
	for i := range node.Commands {
		child := &node.Commands[i]
		if commandVisibleInHelp(child, maintainerHelp) {
			commands = append(commands, child)
		}
	}
	sortCommands(commands)
	return commands
}

// firstHelpLine keeps root help concise when command detail text spans multiple lines.
func firstHelpLine(help string) string {
	for _, line := range strings.Split(help, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			return line
		}
	}
	return ""
}
