package files

import (
	"os"
	"path/filepath"
)

// WriteFile creates parent directories and writes content to path.
func WriteFile(path string, content []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, content, 0o644)
}
