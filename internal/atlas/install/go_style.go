package install

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"goforj.dev/internal/atlas/guidelines"
)

// styleHeader lets a later CLI recognize an older snapshot without owning personal edits.
func styleHeader(body []byte) string {
	normalized := bytes.ReplaceAll(body, []byte("\r\n"), []byte("\n"))
	return fmt.Sprintf("<!-- goforj-atlas:go-style sha256=%x -->", sha256.Sum256(normalized))
}

// planGoStyle shares a single offline reference across every selected agent.
func planGoStyle(root string, enabled bool) (guidancePlan, error) {
	dir := filepath.Join(root, ".goforj", "go-style")
	for _, parent := range []string{filepath.Dir(dir), dir} {
		info, err := os.Lstat(parent)
		if os.IsNotExist(err) {
			break
		}
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("expected an ordinary directory at %s", parent)
		}
	}
	pages := guidelines.GoStyleFiles()
	var plan guidancePlan
	for _, relative := range slices.Sorted(maps.Keys(pages)) {
		path := filepath.Join(root, relative)
		previous, mode, err := readInstructionFile(path, 0644)
		if err != nil {
			return nil, err
		}
		if previous != nil {
			header, body, ok := bytes.Cut(previous, []byte("\n"))
			if !ok || string(bytes.TrimSuffix(header, []byte("\r"))) != styleHeader(body) {
				if !enabled {
					continue
				}
				return nil, fmt.Errorf("preserving custom file %s, move it before updating the Google Go Style reference", path)
			}
		} else if !enabled {
			continue
		}
		edit := guidanceEdit{path: path, mode: mode, remove: !enabled}
		if enabled {
			body := pages[relative]
			header := styleHeader(body)
			if bytes.HasPrefix(previous, []byte(header)) {
				continue
			}
			edit.content = append([]byte(header+"\n"), body...)
		}
		plan = append(plan, edit)
	}
	return plan, nil
}
