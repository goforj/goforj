package install

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"goforj.dev/internal/atlas/guidelines"
)

type discoveryAction string

const (
	discoveryInstall discoveryAction = "install"
	discoveryUpdate  discoveryAction = "update"
	discoveryRemove  discoveryAction = "remove"
	discoveryCheck   discoveryAction = "check"
)

// InstallDiscovery keeps a local configuration problem from failing a completed Project setup.
func InstallDiscovery(selected []string, dry bool) {
	if !slices.Contains(selected, "codex") {
		return
	}
	if err := runDiscovery(discoveryInstall, dry, nil, false); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: skipped user-wide Codex discovery: %v\n", err)
	}
}

// runDiscovery deliberately bypasses Project detection so setup works from any directory.
func runDiscovery(action discoveryAction, dry bool, selected []string, projectFlags bool) error {
	if projectFlags || (len(selected) > 0 && !slices.Equal(selected, []string{"codex"})) {
		return fmt.Errorf("--global supports only Codex and cannot be combined with Project settings")
	}
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		dir, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		home = filepath.Join(dir, ".codex")
	}
	if !filepath.IsAbs(home) {
		return fmt.Errorf("CODEX_HOME must be an absolute path")
	}
	path := filepath.Join(home, "AGENTS.md")
	if action != discoveryRemove {
		override := filepath.Join(home, "AGENTS.override.md")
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
	next, present, err := guidelines.DiscoveryBlock(string(content), action == discoveryRemove)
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
		fmt.Printf("Codex discovery: %s (%s)\n", state, path)
		return nil
	}
	if dry {
		fmt.Printf("Would %s Codex discovery in %s\n", action, path)
		return nil
	}
	if err := writeDiscovery(path, []byte(next), mode); err != nil {
		return err
	}
	if action == discoveryRemove {
		fmt.Printf("Removed GoForj discovery from %s. Start a new Codex session.\n", path)
	} else {
		fmt.Printf("Added or refreshed GoForj discovery in %s. Start a new Codex session.\n", path)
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
