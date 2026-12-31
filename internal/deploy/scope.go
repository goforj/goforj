package deploy

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"goforj.dev/project"
)

// AppOwnedCommand preserves App ownership of command names introduced by deployment support.
// These names belong to the framework only when no App selector precedes them.
func AppOwnedCommand(name string) bool {
	switch name {
	case "up", "ps", "logs", "start", "stop", "restart", "use", "deploy", "host:provision",
		"deploy:render", "deploy:status", "deploy:settings", "deploy:listen", "deploy:ci", "deploy:rollback", "deploy:unroute":
		return true
	default:
		return false
	}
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
	switch args[0] {
	case "up", "down", "ps", "logs", "start", "stop", "restart":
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
	switch name {
	case "dev", "build", "new", "generate", "render", "run", "use", "deploy", "host:provision",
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
