package cli

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"

	"goforj.dev/cli/help"
	"goforj.dev/command"
	"goforj.dev/project"
)

var candidatePattern = regexp.MustCompile("^[a-zA-Z0-9_:-]+$")

// validCandidate restricts shell output to one safe token per line.
func validCandidate(s string) bool { return candidatePattern.MatchString(s) }

// findCommand matches aliases using the same precedence as the launcher.
func findCommand(nodes []*command.Help, name string) *command.Help {
	for _, n := range nodes {
		if name != "" && (n.Name == name || slices.Contains(n.Aliases, name)) {
			return n
		}
	}
	return nil
}

// completions treats the last word as a prefix, including an empty word after a space.
func completions(root *command.Help, words []string, generated bool) []string {
	if len(words) == 0 || slices.Contains(words[:len(words)-1], "--") {
		return nil
	}
	prefix, args := words[len(words)-1], words[:len(words)-1]
	if len(args) > 0 && args[0] == "help" {
		args = args[1:]
	}
	app, remaining, scoped := resolveAppPrefix(args, generated)
	if !scoped {
		app = project.DefaultAppName
	}
	args = remaining
	if len(args) > 0 && args[0] == "help" {
		args = args[1:]
	}
	var candidates []string
	nodes := make([]*command.Help, 0, len(root.Commands))
	for i := range root.Commands {
		nodes = append(nodes, &root.Commands[i])
	}
	if generated && isConventionalSourceApp(app) && (len(args) == 0 || !isNativeCommandName(args[0])) {
		nodes = append(nodes, discoverCommands(app).nodes...)
	}
	current := root
	if len(args) == 0 {
		if !scoped {
			candidates = append(candidates, conventionalAppHelpApps(generated)...)
			candidates = append(candidates, "help")
		}
		for _, node := range nodes {
			if node.Hidden {
				continue
			}
			candidates = append(candidates, node.Name)
			candidates = append(candidates, node.Aliases...)
		}
	} else {
		current = findCommand(nodes, args[0])
		if current == nil || current.Hidden {
			return nil
		}
		if current.Name == "completion" && len(args) == 1 && !strings.HasPrefix(prefix, "-") {
			return slices.DeleteFunc([]string{"bash", "zsh"}, func(s string) bool { return !strings.HasPrefix(s, prefix) })
		}
	}
	if strings.HasPrefix(prefix, "-") || current != root {
		candidates = append(candidates, "--help", "-h")
		for _, flag := range current.Flags {
			if flag.Hidden || (flag.Name == "version" && current != root) {
				continue
			}
			candidates = append(candidates, "--"+flag.Name)
			for _, alias := range flag.Aliases {
				if len([]rune(alias)) == 1 {
					candidates = append(candidates, "-"+alias)
				} else if alias != "" {
					candidates = append(candidates, "--"+alias)
				}
			}
			if flag.Short != 0 {
				candidates = append(candidates, "-"+string(flag.Short))
			}
		}
	}
	candidates = slices.DeleteFunc(candidates, func(s string) bool { return !strings.HasPrefix(s, prefix) || !validCandidate(s) })
	slices.Sort(candidates)
	return slices.Compact(candidates)
}

// normalizeHelp accepts both help <app> <command> and <app> help <command>.
func normalizeHelp(args []string, generated bool) []string {
	if len(args) < 2 || slices.Contains(args, "--") {
		return args
	}
	if args[0] == "help" {
		return append(slices.Clone(args[1:]), "--help")
	}
	if _, rest, ok := resolveAppPrefix(args, generated); ok && len(rest) > 1 && rest[0] == "help" {
		return append(append([]string{args[0]}, rest[1:]...), "--help")
	}
	return args
}

// reportPartial keeps runtime-only commands discoverable without executing them implicitly.
func reportPartial(app string) {
	fmt.Fprintf(os.Stderr, "Some commands could not be read from source. For runtime help, run go run ./cmd/%s --help\n", app)
}

// printSourceHelp handles ordinary help requests before environment setup or App delegation.
func printSourceHelp(args []string) bool {
	app, rest, scoped := resolveAppPrefix(args, true)
	if !scoped {
		app = project.DefaultAppName
	}
	if !isConventionalSourceApp(app) {
		return false
	}
	if scoped && isRootHelp(rest) {
		c := discoverCommands(app)
		fmt.Print(c.sourceHelp(app, true))
		if c.partial {
			reportPartial(app)
		}
		return true
	}
	if len(rest) != 2 || (rest[1] != "--help" && rest[1] != "-h") || isNativeCommandName(rest[0]) {
		return false
	}
	c := discoverCommands(app)
	node := findCommand(c.nodes, rest[0])
	if node == nil {
		return false
	}
	prefix := "forj"
	if scoped {
		prefix += " " + app
	}
	node.Description = strings.ReplaceAll(node.Description, "  forj ", "  "+prefix+" ")
	if os.Args[0] != "forj" {
		node.Description = strings.ReplaceAll(node.Description, "  "+os.Args[0]+" ", "  "+prefix+" ")
	}
	help.PrintCommandHelp(os.Stdout, node)
	return true
}
