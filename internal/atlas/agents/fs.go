package agents

import (
	"os"
	"path/filepath"
)

// fileExists keeps adapter detection tolerant of missing optional agent files.
func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// dirExists keeps adapter detection tolerant of missing optional agent directories.
func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// WriteNativeFile creates an agent configuration or skill file in its native directory.
func WriteNativeFile(path string, content []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, content, 0o644)
}
