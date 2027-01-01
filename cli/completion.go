package cli

import (
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"

	"goforj.dev/cli/help"
	"goforj.dev/command"
	"goforj.dev/internal/clioutput"
	"goforj.dev/internal/deploy"
	"goforj.dev/internal/deploy/targets"
	"goforj.dev/project"
)

var candidatePattern = regexp.MustCompile("^[a-zA-Z0-9_:.-]+$")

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
	if len(words) == 0 {
		return nil
	}
	prefix, args := words[len(words)-1], words[:len(words)-1]
	release, err := deploy.OneOffRelease(args)
	if err != nil {
		return nil
	}
	if release != nil {
		args = release
	} else if candidates, bound := deploy.Completions(args); bound {
		return matchingSuggestions(candidates, prefix)
	}
	if len(args) == 1 && args[0] == "--" {
		return matchingSuggestions(conventionalAppHelpApps(generated), prefix)
	}
	if slices.Contains(args, "--") && args[0] != "--" {
		return nil
	}
	if len(args) > 0 && args[0] == "help" {
		args = args[1:]
	}
	app, remaining, scoped := resolveAppPrefix(args, generated)
	if !scoped {
		app = project.DefaultAppName
	}
	args = remaining
	if slices.Contains(args, "--") {
		return nil
	}
	if len(args) > 0 && args[0] == "help" {
		args = args[1:]
	}
	var candidates []string
	nodes := make([]*command.Help, 0, len(root.Commands))
	for i := range root.Commands {
		nodes = append(nodes, &root.Commands[i])
	}
	nativeNodes := nodes
	appRuntime := scoped && scopedAppCommand(args)
	if appRuntime {
		nodes = nil
	}
	if generated && isConventionalSourceApp(app) && (len(args) == 0 || !isNativeCommandName(args[0]) || appRuntime) {
		nodes = append(nodes, discoverCommands(app).nodes...)
	}
	if len(args) == 0 {
		if !scoped {
			for _, name := range conventionalAppHelpApps(generated) {
				if isNativeCommandName(name) {
					candidates = append(candidates, "--")
				} else {
					candidates = append(candidates, name)
				}
			}
			candidates = append(candidates, "help")
			// Service controls already come from the native command tree.
			// The deployed App can supply about even in a fresh checkout.
			if os.Getenv("CI") == "" && strings.HasPrefix("about", prefix) {
				if selection, err := targets.Active(); err == nil && selection.Name != "" {
					candidates = append(candidates, "about")
				}
			}
		}
		for _, node := range nodes {
			if !node.Hidden && !(scoped && deploy.StackOnlyCommand(node.Name)) {
				candidates = append(candidates, node.Name)
				candidates = append(candidates, node.Aliases...)
			}
		}
		if strings.HasPrefix(prefix, "-") {
			candidates = append(candidates, root.Complete([]string{prefix})...)
		}
	} else {
		current := findCommand(nodes, args[0])
		if current == nil || current.Hidden || scoped && deploy.StackOnlyCommand(current.Name) {
			return nil
		}
		// Complete from metadata only. The App may not have a binary yet.
		h := *current
		h.Flags = append(slices.Clip(h.Flags), command.Input{Name: "help", Short: 'h', Bool: true})
		if release == nil && (args[len(args)-1] == "--target" || strings.HasPrefix(prefix, "--target=")) &&
			(h.Name == "deploy" || strings.HasPrefix(h.Name, "deploy:")) && slices.Contains(nativeNodes, current) {
			addManagedTargetChoices(&h)
		}
		candidates = h.Complete(append(slices.Clip(args[1:]), prefix))
		if release != nil {
			candidates = slices.DeleteFunc(candidates, func(flag string) bool {
				return flag == "--target" || flag == "--no-interaction" && slices.Contains(release, flag)
			})
		}
	}
	return matchingSuggestions(candidates, prefix)
}

// addManagedTargetChoices reads shared destinations only when an existing target flag needs values.
func addManagedTargetChoices(h *command.Help) {
	for i := range h.Flags {
		if h.Flags[i].Name != "target" {
			continue
		}
		cfg, err := targets.Load()
		if err == nil {
			h.Flags[i].Choices = slices.Collect(maps.Keys(cfg.Targets))
		}
		return
	}
}

// matchingSuggestions applies the same shell-token restrictions to source and deployed commands.
func matchingSuggestions(candidates []string, prefix string) []string {
	candidates = slices.DeleteFunc(candidates, func(s string) bool { return !strings.HasPrefix(s, prefix) || !safeSuggestion(s) })
	slices.Sort(candidates)
	return slices.Compact(candidates)
}

// safeSuggestion allows an inline value only when both parts are safe shell tokens.
func safeSuggestion(s string) bool {
	name, value, inline := strings.Cut(s, "=")
	return validCandidate(name) && (!inline || strings.HasPrefix(name, "-") && validCandidate(value))
}

// normalizeHelp accepts both help <app> <command> and <app> help <command>.
func normalizeHelp(args []string, generated bool) []string {
	if len(args) > 0 && args[0] == "--" {
		if app, rest, ok := resolveAppPrefix(args, generated); ok && len(rest) > 1 && rest[0] == "help" && scopedAppCommand(rest) && !slices.Contains(rest, "--") {
			return append(append([]string{"--", app}, rest[1:]...), "--help")
		}
	}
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
	if scoped && clioutput.IsRootHelp(rest) {
		c := discoverCommands(app)
		fmt.Print(c.sourceHelp(app, true))
		if c.partial {
			reportPartial(app)
		}
		return true
	}
	if len(rest) != 2 || (rest[1] != "--help" && rest[1] != "-h") || isNativeCommandName(rest[0]) && !(scoped && scopedAppCommand(rest)) {
		return false
	}
	c := discoverCommands(app)
	node := findCommand(c.nodes, rest[0])
	if node == nil {
		return false
	}
	prefix := "forj"
	if scoped {
		prefix = appCommandPrefix(app)
	}
	node.Description = strings.ReplaceAll(node.Description, "  forj ", "  "+prefix+" ")
	if os.Args[0] != "forj" {
		node.Description = strings.ReplaceAll(node.Description, "  "+os.Args[0]+" ", "  "+prefix+" ")
	}
	help.PrintCommandHelp(os.Stdout, node)
	return true
}
