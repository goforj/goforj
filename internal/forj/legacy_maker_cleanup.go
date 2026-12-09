package forj

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"go/format"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// inspectLegacyMakers checks the entire old package before replacing its command registrations.
func inspectLegacyMakers(root, module string) ([]string, error) {
	dir := filepath.Join(root, "internal", "makecmd")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	stock := slices.ContainsFunc(entries, func(entry fs.DirEntry) bool {
		return entry.Name() == "make_command_cmd.go"
	})
	if !stock {
		return nil, nil
	}
	for _, path := range []string{filepath.Dir(dir), dir} {
		info, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return nil, fmt.Errorf("preserving legacy maker package at symlink %s; review its registration before upgrading", path)
		}
	}

	var files []string
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || !matchesLegacyMaker(dir, module, name) {
			return nil, fmt.Errorf("preserving customized internal/makecmd/%s; move the custom maker package and register its commands in app/commands.go before rendering", name)
		}
		files = append(files, name)
	}
	return files, nil
}

// matchesLegacyMaker requires the renderer's exact contents, independent of the Project's module path.
func matchesLegacyMaker(dir, module, name string) bool {
	digests := legacyMakerDigests[name]
	if len(digests) == 0 {
		return false
	}
	path := filepath.Join(dir, name)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	source, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	source = bytes.ReplaceAll(source, []byte("\r\n"), []byte("\n"))
	if strings.HasSuffix(name, ".go") {
		formatted, err := format.Source(source)
		if err != nil || !bytes.Equal(source, formatted) {
			return false
		}
		source = bytes.ReplaceAll(source, []byte(`"`+module+"/internal/"), []byte(`"example.invalid/goforj-project/internal/`))
		source, err = format.Source(source)
		if err != nil {
			return false
		}
	}
	return slices.Contains(digests, fmt.Sprintf("%x", sha256.Sum256(source)))
}

// removeUnusedLegacyMakers retires the old package after Wire succeeds and its last consumer has moved.
func removeUnusedLegacyMakers(root, module string, files []string) error {
	if len(files) == 0 {
		return nil
	}
	dir := filepath.Join(root, "internal", "makecmd")
	oldImport := []byte(module + "/internal/makecmd")
	used := false
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if path == dir || entry.Name() == ".git" || entry.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(path) != ".go" {
			return nil
		}
		if !entry.Type().IsRegular() {
			// A linked Go source can still import the local maker package.
			used = true
			return filepath.SkipAll
		}
		source, err := os.ReadFile(path)
		if err == nil && bytes.Contains(source, oldImport) {
			used = true
			return filepath.SkipAll
		}
		return err
	})
	if used || err != nil {
		return err
	}
	current, err := inspectLegacyMakers(root, module)
	if err != nil || len(current) == 0 {
		return err
	}
	if !slices.Equal(current, files) {
		return fmt.Errorf("internal/makecmd changed during render; preserving the package")
	}
	// Keeping the identifying file until last lets a later render finish an interrupted cleanup.
	files = append(slices.DeleteFunc(files, func(name string) bool { return name == "make_command_cmd.go" }), "make_command_cmd.go")
	for _, name := range files {
		if !matchesLegacyMaker(dir, module, name) {
			return fmt.Errorf("legacy maker %s changed during render; preserving it", name)
		}
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	return os.Remove(dir)
}
