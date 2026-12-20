package makecmd

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"goforj.dev/str/v3"

	"goforj.dev/project"
)

const nativeCommandNamesEnv = "FORJ_NATIVE_COMMAND_NAMES"

var commandMetadataPattern = regexp.MustCompile(`\b(name|aliases):"([^"]+)"`)

// CommandNameOwners supplies existing command ownership lazily so make:command can reject collisions after delegation.
type CommandNameOwners func() map[string]string

// validateCommandNameAvailable rejects names already owned by the CLI or a Project command.
func (c *CommandCmd) validateCommandNameAvailable(target commandTarget) error {
	owners := map[string]string{}
	reserved := c.ReservedCommandNames
	if reserved == nil {
		reserved = delegatedNativeCommandNames
	}
	mergeCommandNameOwnerFunc(owners, reserved)
	mergeCommandNameOwners(owners, discoverProjectCommandNames(".", target.outputPath))
	return validateCommandNameAvailable(target.commandName, owners)
}

// validateCommandNameAvailable rejects names already owned by the CLI or a Project command.
func validateCommandNameAvailable(name string, owners map[string]string) error {
	clean := normalizeCommandName(name)
	if clean == "" {
		return nil
	}
	if owner, ok := owners[clean]; ok {
		return fmt.Errorf("command name %q is already used by %s; choose an app-specific name such as reports:sync", name, owner)
	}
	return nil
}

// mergeCommandNameOwners normalizes registrations before checking for collisions.
func mergeCommandNameOwners(dst, src map[string]string) {
	for name, owner := range src {
		clean := normalizeCommandName(name)
		if clean == "" {
			continue
		}
		dst[clean] = owner
	}
}

// mergeCommandNameOwnerFunc includes reservations supplied by the delegating command.
func mergeCommandNameOwnerFunc(dst map[string]string, src CommandNameOwners) {
	if src == nil {
		return
	}
	mergeCommandNameOwners(dst, src())
}

// delegatedNativeCommandNames reserves the native CLI names supplied by the delegating forj process.
func delegatedNativeCommandNames() map[string]string {
	owners := map[string]string{}
	for _, name := range splitCommandNames(os.Getenv(nativeCommandNamesEnv)) {
		if clean := normalizeCommandName(name); clean != "" {
			owners[clean] = "GoForj command"
		}
	}
	return owners
}

// discoverProjectCommandNames finds commands that would collide with newly generated App commands.
func discoverProjectCommandNames(root, destination string) map[string]string {
	owners := map[string]string{"make:command": "GoForj maker", "make:migration": "GoForj maker"}
	if config, err := project.LoadProjectConfigAt(root); err == nil {
		components := project.ProjectComponents(config)
		for name, enabled := range map[string]bool{
			"make:policy":     components.Authorization,
			"make:controller": components.WebAPI || components.WebUI,
			"make:event":      components.Events, "make:subscriber": components.Events,
			"make:job": components.Jobs, "make:queue": components.Jobs,
			"make:schedule": components.Scheduler, "make:model": components.HasDatabase(),
		} {
			if enabled {
				owners[name] = "GoForj maker"
			}
		}
	}
	for _, dir := range []string{
		filepath.Join(root, "internal"),
		filepath.Join(root, "migrations"),
	} {
		discoverCommandNamesInDir(dir, destination, owners)
	}
	return owners
}

// discoverCommandNamesInDir collects names and aliases already declared in Project source.
func discoverCommandNamesInDir(dir, destination string, owners map[string]string) {
	_ = filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry == nil {
			return nil
		}
		if entry.IsDir() {
			switch entry.Name() {
			case ".git", "node_modules", "vendor":
				return filepath.SkipDir
			default:
				return nil
			}
		}
		// The source planner separately verifies that this exact file matches the scaffold.
		if path == filepath.Clean(destination) {
			return nil
		}
		if !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil
		}
		for _, match := range commandMetadataPattern.FindAllStringSubmatch(string(data), -1) {
			if len(match) != 3 {
				continue
			}
			for _, name := range splitCommandNames(match[2]) {
				if clean := normalizeCommandName(name); clean != "" {
					owners[clean] = fmt.Sprintf("generated App command metadata in %s", filepath.ToSlash(path))
				}
			}
		}
		return nil
	})
}

// splitCommandNames accepts the delimiters used in CLI name and alias lists.
func splitCommandNames(value string) []string {
	return strings.FieldsFunc(value, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n'
	})
}

// normalizeCommandName compares command names independently of case and surrounding whitespace.
func normalizeCommandName(name string) string {
	return str.Of(name).TrimSpace().ToLower().String()
}
