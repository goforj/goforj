package targets

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"goforj.dev/internal/atomicfile"
	"gopkg.in/yaml.v3"
)

// Selection pins a private choice to its transport and observed Docker daemon ID.
// Host may also contain a credential-free DOCKER_HOST URI. Callers must compare
// these values with current configuration and Docker inspection before execution.
type Selection struct {
	Name    string `yaml:"name"`
	Project string `yaml:"project"`
	Binding string `yaml:"binding,omitempty"`
	Host    string `yaml:"host,omitempty"`
	Context string `yaml:"context,omitempty"`
	Daemon  string `yaml:"daemon"`
}

// savedSelection keeps checkout identity private even when teammates share the same target.
type savedSelection struct {
	Selection `yaml:",inline"`
	Checkout  string `yaml:"checkout"`
}

// checkoutIdentity distinguishes a new clone at a reused path from edits and branch switches.
// Include the Git directory or worktree file when present, without invoking Git or writing to the checkout.
func checkoutIdentity() (string, error) {
	root, err := fileIdentity(".")
	if err != nil {
		return "", err
	}
	git, err := fileIdentity(".git")
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(root+"\x00"+git))), nil
}

// Active reads the selection for this canonical checkout without consulting Docker.
// POSIX permission bits are checked only on systems that implement them.
func Active() (Selection, error) {
	var selection Selection
	path, err := selectionPath()
	if err != nil {
		return selection, err
	}
	directory, err := os.Lstat(filepath.Dir(path))
	if errors.Is(err, os.ErrNotExist) {
		return selection, nil
	}
	if err != nil {
		return selection, err
	}
	if !directory.IsDir() || (runtime.GOOS != "windows" && directory.Mode().Perm()&0077 != 0) {
		return selection, errors.New("active deployment selection directory must be a private regular directory")
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return selection, nil
	}
	if err != nil {
		return selection, err
	}
	if !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		return selection, errors.New("active deployment selection must be a private regular file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return selection, err
	}
	var saved savedSelection
	if _, err := decode(data, &saved); err != nil {
		return Selection{}, fmt.Errorf("read active deployment selection: %w", err)
	}
	selection = saved.Selection
	if err := validateSelection(selection); err != nil {
		return Selection{}, err
	}
	if raw, err := hex.DecodeString(saved.Checkout); err != nil || len(raw) != sha256.Size {
		return Selection{}, fmt.Errorf("verify this checkout with forj use %s or clear the saved selection with forj use local", selection.Name)
	}
	id, err := checkoutIdentity()
	if err != nil {
		return Selection{}, err
	}
	if id != saved.Checkout {
		return Selection{}, nil
	}
	return selection, nil
}

// Select persists a verified destination or clears it for the empty and local names.
func Select(s Selection) error {
	path, err := selectionPath()
	if err != nil {
		return err
	}
	if s.Name == "" || s.Name == "local" {
		err := os.Remove(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := validateSelection(s); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	info, err := os.Lstat(filepath.Dir(path))
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("active deployment selection directory must be a regular directory")
	}
	if err := os.Chmod(filepath.Dir(path), 0700); err != nil {
		return err
	}
	id, err := checkoutIdentity()
	if err != nil {
		return err
	}
	data, err := yaml.Marshal(savedSelection{Selection: s, Checkout: id})
	if err != nil {
		return err
	}
	return atomicfile.Write(path, data, 0600)
}

// validateSelection requires enough information for callers to detect destination changes.
func validateSelection(s Selection) error {
	if err := ValidateName(s.Name); err != nil {
		return err
	}
	if s.Binding != "" && s.Binding != s.Name+".yml" {
		return errors.New("active target has an invalid Compose binding")
	}
	if !ValidProject(s.Project) {
		return errors.New("active target requires a valid Compose project")
	}
	if strings.TrimSpace(s.Daemon) == "" || strings.ContainsAny(s.Daemon, "\r\n\t ") {
		return errors.New("active target requires an observed Docker daemon ID")
	}
	return validateTransport(s.Host, s.Context, true)
}

// selectionPath isolates independent checkouts while treating symlink aliases as one checkout.
func selectionPath() (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	canonical, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return "", err
	}
	config := os.Getenv("FORJ_CONFIG_DIR")
	if config == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		config = filepath.Join(base, "forj")
	}
	if !filepath.IsAbs(config) {
		return "", errors.New("FORJ_CONFIG_DIR must be an absolute path")
	}
	digest := sha256.Sum256([]byte(canonical))
	return filepath.Join(config, "deploy-targets", hex.EncodeToString(digest[:])+".yaml"), nil
}
