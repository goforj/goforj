package deploy

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"goforj.dev/internal/compose"
	"goforj.dev/project"
)

// deploymentOperation keeps stack ownership and safeguards beside the advertised command.
// source selects the checkout workflow. appOwned preserves existing App selectors.
type deploymentOperation struct {
	name, summary, usage string
	flags                []serviceFlag
	mutates              bool
	source               bool
	appOwned             bool
}

// serviceFlag keeps accepted spellings and value arity together for stack operations.
type serviceFlag struct {
	name       string
	aliases    []string
	takesValue bool
}

// matches resolves aliases so validation and completion share the accepted spellings.
func (f serviceFlag) matches(name string) bool {
	return f.name == name || slices.Contains(f.aliases, name)
}

// activationFlags keeps deploy and up on the same Compose option allowlist.
var activationFlags = []serviceFlag{
	{name: "--build"},
	{name: "--pull", takesValue: true},
	{name: "--scale", takesValue: true},
	{name: "--wait-timeout", takesValue: true},
}

// deploymentOperations is shared by routing, validation, help and completion.
// down predates deployment support and keeps its framework ownership after an App selector.
var deploymentOperations = []deploymentOperation{
	{
		name: "up", summary: "Start services in the background and wait for readiness",
		usage: "[SERVICE...] [--build] [--pull POLICY] [--scale SERVICE=N] [--wait-timeout SECONDS]",
		flags: activationFlags, mutates: true, appOwned: true,
	},
	{
		name: "deploy", summary: "Rebuild and start the stack, running configured migrations first",
		flags: activationFlags, mutates: true, source: true, appOwned: true,
	},
	{
		name: "ps", summary: "Show service status and published ports", usage: "[SERVICE...] [--all] [--format json] [--quiet]",
		flags: []serviceFlag{
			{name: "--all", aliases: []string{"-a"}},
			{name: "--format", takesValue: true},
			{name: "--quiet", aliases: []string{"-q"}},
		}, appOwned: true,
	},
	{
		name: "logs", summary: "Read or follow service logs (last " + compose.DefaultLogTail + " lines per service by default)",
		usage: "[SERVICE...] [--tail N|all] [--since TIME] [-f]",
		flags: []serviceFlag{
			{name: "--follow", aliases: []string{"-f"}},
			{name: "--tail", takesValue: true},
			{name: "--since", takesValue: true},
		}, appOwned: true,
	},
	{name: "restart", summary: "Restart services", usage: "[SERVICE...]", mutates: true, appOwned: true},
	{name: "stop", summary: "Stop services and keep their containers", usage: "[SERVICE...]", mutates: true, appOwned: true},
	{name: "start", summary: "Start stopped services", usage: "[SERVICE...]", mutates: true, appOwned: true},
	{name: "down", summary: "Remove the stack and keep named volumes", mutates: true},
}

// operationPolicy resolves exact names so unknown App commands acquire no stack privileges.
func operationPolicy(name string) (deploymentOperation, bool) {
	for _, op := range deploymentOperations {
		if op.name == name {
			return op, true
		}
	}
	return deploymentOperation{}, false
}

// appendFlags preserves spelling order while extending the caller's completion list.
func (op deploymentOperation) appendFlags(names []string) []string {
	for _, flag := range op.flags {
		names = append(names, flag.aliases...)
		names = append(names, flag.name)
	}
	return names
}

// flag resolves only this operation's accepted options, keeping aliases and arity together.
func (op deploymentOperation) flag(name string) (serviceFlag, bool) {
	for _, flag := range op.flags {
		if flag.matches(name) {
			return flag, true
		}
	}
	return serviceFlag{}, false
}

// isDeploymentOperation reserves only stack commands, leaving other names available to Apps.
func isDeploymentOperation(name string) bool {
	_, ok := operationPolicy(name)
	return ok
}

// releaseCommands lists checkout commands that take a shared target. A custom
// Compose binding owns its own deploy operation and never ships source.
var releaseCommands = []string{
	"deploy", "deploy:status", "deploy:rollback", "deploy:unroute",
	"deploy:settings", "deploy:ci", "deploy:listen",
}

// deploymentSourceCommands also reserves checkout workflows without a shared target.
var deploymentSourceCommands = slices.Concat([]string{"use", "host:provision", "deploy:render"}, releaseCommands)

// StackOnlyCommand prevents suggestions and routing from turning a single
// App selection into an implicit operation on the entire Compose project.
func StackOnlyCommand(name string) bool {
	op, ok := operationPolicy(name)
	return ok && !op.appOwned
}

// AppOwnedCommand preserves App ownership of command names introduced by deployment support.
// These names belong to the framework only when no App selector precedes them.
func AppOwnedCommand(name string) bool {
	op, _ := operationPolicy(name)
	return op.appOwned || slices.Contains(deploymentSourceCommands, name)
}

// scopedRuntimeCommand resolves new framework names as App commands after an App selector.
func scopedRuntimeCommand(args []string) bool {
	args = runtimeArgs(args)
	if len(args) > 1 && args[0] == "help" {
		return scopedRuntimeCommand(args[1:])
	}
	return len(args) > 0 && AppOwnedCommand(args[0]) || runtimeCommand(args)
}

// runtimeArgs separates framework flags from arguments owned by the App.
// Unknown flags stay in the runtime path to prevent a local fallback.
func runtimeArgs(args []string) []string {
	for len(args) > 0 {
		name, _, _ := strings.Cut(args[0], "=")
		switch name {
		case "--dev", "--x", "-x":
			args = args[1:]
		default:
			return args
		}
	}
	return args
}

// runtimeCommand keeps source workflows local while App commands and their
// help use the same deployment, regardless of the help spelling.
func runtimeCommand(args []string) bool {
	args = runtimeArgs(args)
	if len(args) == 0 {
		return false
	}
	if args[0] == "help" {
		return len(args) > 1 && runtimeCommand(args[1:])
	}
	if args[0] == "--help" || args[0] == "-h" || args[0] == "--version" || args[0] == "completion" || args[0] == "__complete" {
		return false
	}
	if args[0] == "--" {
		if len(args) < 3 {
			return true
		}
		if len(args) == 3 && (args[2] == "--help" || args[2] == "-h" || args[2] == "help") {
			return true
		}
		return scopedRuntimeCommand(args[2:])
	}
	if sourceCommand(args[0]) {
		return false
	}
	if isDeploymentOperation(args[0]) {
		return true
	}
	if len(args) > 1 && scopeApp(args[0]) {
		if args[1] == "--help" || args[1] == "-h" || args[1] == "help" && len(args) == 2 {
			return true
		}
		return scopedRuntimeCommand(args[1:])
	}
	return true
}

// sourceCommand lists authoring commands independently of an App's runtime grammar.
func sourceCommand(name string) bool {
	if op, ok := operationPolicy(name); ok {
		return op.source
	}
	if slices.Contains(deploymentSourceCommands, name) {
		return true
	}
	switch name {
	case "dev", "build", "new", "generate", "render", "run",
		"completion", "__complete", "help", "openapi:validate", "resources:list", "resources:show", "resources:migrate",
		"test:render", "test:renders", "test:integration", "test:console", "test:openapi":
		return true
	}
	for _, prefix := range []string{"dev:", "build:", "env:", "make:", "project:", "atlas:", "deploy:", "scenario:", "bench:", "backup:"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// explicitSourceCommand rejects source workflows before a one-shot target can contact its host.
// App selectors stay opaque so an explicitly selected App can own commands such as build.
func explicitSourceCommand(args []string) bool {
	args = runtimeArgs(args)
	if len(args) == 0 {
		return false
	}
	if args[0] == "help" {
		return !slices.Contains(args, "--") && explicitSourceCommand(args[1:])
	}
	return explicitSourceName(args[0])
}

// explicitSourceName also tells help which App names need the explicit selector
// after the CLI has already consumed "use TARGET".
func explicitSourceName(name string) bool {
	switch name {
	case "deploy", "use", "completion", "__complete":
		return false
	}
	return sourceCommand(name)
}

// scopeApp recognizes checkout App selectors without loading environment files or executing binaries.
func scopeApp(name string) bool {
	if !project.IsSafeAppName(name) {
		return false
	}
	for _, path := range []string{filepath.Join("cmd", name, "main.go"), filepath.Join("bin", name)} {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return true
		}
	}
	return false
}
