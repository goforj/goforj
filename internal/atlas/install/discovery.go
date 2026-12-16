package install

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"goforj.dev/internal/atlas/agents"
	"goforj.dev/internal/atlas/guidelines"
)

type discoveryAction string

const (
	discoveryInstall discoveryAction = "install"
	discoveryUpdate  discoveryAction = "update"
	discoveryRemove  discoveryAction = "remove"
	discoveryCheck   discoveryAction = "check"
)

// InstallDiscovery keeps user configuration conflicts from failing a completed Project setup.
func InstallDiscovery(selected []string, dry bool) {
	if len(selected) == 0 {
		return
	}
	if err := runDiscovery(discoveryInstall, dry, selected, false, false); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: skipped user-wide discovery for affected agents: %v\n", err)
	}
}

// runDiscovery validates the selection before touching any files and reports each client independently.
func runDiscovery(action discoveryAction, dry bool, names []string, all, projectFlags bool) error {
	if projectFlags || (all && len(names) > 0) {
		return fmt.Errorf("--global cannot combine Project settings, --no-global or conflicting agent selections")
	}
	if len(names) == 0 && !all {
		if action == discoveryInstall {
			for _, agent := range agents.Builtins() {
				path, err := agent.DiscoveryPath()
				if err != nil {
					return err
				}
				if _, err := os.Lstat(path); err == nil || agent.DetectSystem(context.Background()) {
					names = append(names, agent.Name())
				}
			}
			if len(names) == 0 {
				names = []string{agents.Codex.Name()}
			}
		} else {
			all = true
		}
	}
	selected, err := NewInstaller().selectAgents(context.Background(), Options{Agents: names, AllAgents: all})
	if err != nil {
		return err
	}
	var failures []error
	for _, agent := range selected {
		if err := manageDiscovery(agent, action, dry); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", agent.DisplayName(), err))
		}
	}
	return errors.Join(failures...)
}

// manageDiscovery uses the same anchored rule for every native instruction format.
func manageDiscovery(agent agents.Agent, action discoveryAction, dry bool) error {
	path, err := agent.DiscoveryPath()
	if err != nil {
		return err
	}
	if agent == agents.Codex && action != discoveryRemove {
		override := filepath.Join(filepath.Dir(path), "AGENTS.override.md")
		data, _, err := readDiscovery(override)
		if err != nil {
			return err
		}
		if len(bytes.TrimSpace(data)) > 0 {
			return fmt.Errorf("%s takes precedence over %s, so Codex will skip discovery there", override, path)
		}
	}
	content, mode, err := readDiscovery(path)
	if err != nil {
		return err
	}
	original := string(content)
	// Copilot reads this modular file in both the CLI and VS Code.
	if agent == agents.Copilot && original == "" && action == discoveryInstall {
		original = "---\napplyTo: \"**/*\"\n---\n"
	}
	next, present, err := guidelines.DiscoveryBlock(original, action == discoveryRemove)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	state := "current"
	if !present {
		state = "absent"
	} else if next != string(content) {
		state = "stale"
	}
	if action == discoveryCheck || (action != discoveryInstall && !present) || next == string(content) {
		fmt.Printf("%s discovery: %s (%s)\n", agent.DisplayName(), state, path)
		return nil
	}
	if dry {
		fmt.Printf("Would %s %s discovery in %s\n", action, agent.DisplayName(), path)
		return nil
	}
	if err := writeDiscovery(path, []byte(next), mode); err != nil {
		return err
	}
	if action == discoveryRemove {
		fmt.Printf("Removed GoForj discovery from %s. Start a new session.\n", path)
	} else {
		fmt.Printf("Added or refreshed GoForj discovery in %s. Start a new session.\n", path)
	}
	return nil
}

// writeDiscovery replaces the file only after the complete instructions are on disk.
func writeDiscovery(path string, content []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".atlas-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(content)
	if err == nil {
		err = f.Chmod(mode)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// readDiscovery treats missing instructions as empty and avoids replacing links or opening devices.
func readDiscovery(path string) ([]byte, os.FileMode, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, 0600, nil
	}
	if err != nil {
		return nil, 0, err
	}
	if !info.Mode().IsRegular() {
		return nil, 0, fmt.Errorf("expected a regular file at %s", path)
	}
	data, err := os.ReadFile(path)
	return data, info.Mode().Perm(), err
}
