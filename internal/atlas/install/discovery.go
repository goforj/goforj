package install

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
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
func InstallDiscovery(selected []string, dry, router bool) {
	InstallDiscoveryTo(os.Stdout, selected, dry, router)
}

// InstallDiscoveryTo separates per-file details from warnings and reports whether a new agent session is needed.
func InstallDiscoveryTo(out io.Writer, selected []string, dry, router bool) bool {
	if len(selected) == 0 {
		return false
	}
	run := discoveryRun{out: out}
	if err := run.apply(discoveryInstall, dry, selected, false, false, router); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: skipped user-wide discovery for affected agents: %v\n", err)
	}
	return run.changed
}

// discoveryRun tracks successful writes across clients, including partial installs.
type discoveryRun struct {
	out     io.Writer
	changed bool
}

// runDiscovery shows per-client details for explicit Atlas commands.
func runDiscovery(action discoveryAction, dry bool, names []string, all, projectFlags, router bool) error {
	run := discoveryRun{out: os.Stdout}
	return run.apply(action, dry, names, all, projectFlags, router)
}

// apply validates the selection before touching any files and reports each client independently.
func (r *discoveryRun) apply(action discoveryAction, dry bool, names []string, all, projectFlags, router bool) error {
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
	// Resolve the Claude fallback after any selected Claude installation, regardless of flag order.
	for i, agent := range selected {
		if agent == agents.OpenCode {
			copy(selected[i:], selected[i+1:])
			selected[len(selected)-1] = agent
			break
		}
	}
	var failures []error
	var plannedClaude string
	for _, agent := range selected {
		if router {
			if err := r.manageRouter(agent, action, dry); err != nil {
				failures = append(failures, fmt.Errorf("%s: %w", agent.DisplayName(), err))
			}
		}
		if err := r.manageDiscovery(agent, action, dry, plannedClaude); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", agent.DisplayName(), err))
		} else if dry && agent == agents.Claude {
			plannedClaude, _ = agent.DiscoveryPath()
		}
	}
	return errors.Join(failures...)
}

// manageDiscovery uses the same anchored rule for every native instruction format.
func (r *discoveryRun) manageDiscovery(agent agents.Agent, action discoveryAction, dry bool, plannedClaude string) error {
	path, err := agent.DiscoveryPath()
	if err != nil {
		return err
	}
	if agent == agents.Codex && action != discoveryRemove {
		override := filepath.Join(filepath.Dir(path), "AGENTS.override.md")
		data, _, err := readInstructionFile(override, 0600)
		if err != nil {
			return err
		}
		if len(bytes.TrimSpace(data)) > 0 {
			return fmt.Errorf("%s takes precedence over %s, so Codex will skip discovery there", override, path)
		}
	}
	content, mode, err := readInstructionFile(path, 0600)
	if err != nil {
		return err
	}
	if agent == agents.OpenCode && content == nil && action != discoveryRemove {
		if inherited, err := r.openCodeFallback(action, plannedClaude); inherited || err != nil {
			return err
		}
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
		fmt.Fprintf(r.out, "%s discovery: %s (%s)\n", agent.DisplayName(), state, path)
		return nil
	}
	if dry {
		fmt.Fprintf(r.out, "Would %s %s discovery in %s\n", action, agent.DisplayName(), path)
		return nil
	}
	if err := writeDiscovery(path, []byte(next), mode); err != nil {
		return err
	}
	r.changed = true
	if action == discoveryRemove {
		fmt.Fprintf(r.out, "Removed GoForj discovery from %s. Start a new session.\n", path)
	} else {
		fmt.Fprintf(r.out, "Added or refreshed GoForj discovery in %s. Start a new session.\n", path)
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

// readInstructionFile treats missing instructions as empty and avoids replacing links or opening devices.
func readInstructionFile(path string, defaultMode os.FileMode) ([]byte, os.FileMode, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, defaultMode, nil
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

// openCodeFallback avoids shadowing the user's Claude instructions or editing another client's profile.
func (r *discoveryRun) openCodeFallback(action discoveryAction, plannedClaude string) (bool, error) {
	for _, key := range []string{"OPENCODE_DISABLE_CLAUDE_CODE", "OPENCODE_DISABLE_CLAUDE_CODE_PROMPT"} {
		if value := os.Getenv(key); value == "1" || value == "true" {
			return false, nil
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return false, err
	}
	path := filepath.Join(home, ".claude", "CLAUDE.md")
	data, _, err := readInstructionFile(path, 0600)
	if err == nil && path == plannedClaude && action == discoveryInstall {
		fmt.Fprintf(r.out, "OpenCode would inherit discovery from %s\n", path)
		return true, nil
	}
	if err != nil || data == nil {
		return false, err
	}
	next, present, err := guidelines.DiscoveryBlock(string(data), false)
	if err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	if present && path == plannedClaude && action == discoveryUpdate {
		fmt.Fprintf(r.out, "OpenCode would inherit discovery from %s\n", path)
		return true, nil
	}
	if present && next == string(data) {
		fmt.Fprintf(r.out, "OpenCode discovery: current (inherited from %s)\n", path)
		return true, nil
	}
	if action == discoveryCheck {
		state := "absent"
		if present {
			state = "stale"
		}
		fmt.Fprintf(r.out, "OpenCode discovery: %s (inherited from %s)\n", state, path)
		return true, nil
	}
	if action == discoveryUpdate && !present {
		return true, nil
	}
	return true, fmt.Errorf("creating AGENTS.md would hide %s. To include discovery in that file, run forj atlas:install --global --agent claude", path)
}
