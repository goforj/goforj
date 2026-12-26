// Package atomicfile publishes complete Project files from same-directory temporary files.
package atomicfile

import (
	"io/fs"
	"os"
	"path/filepath"
)

// Write preserves the existing file mode unless the caller requests private credentials.
func Write(path string, data []byte, defaultMode fs.FileMode) error {
	mode := defaultMode.Perm()
	if info, err := os.Stat(path); err == nil {
		if defaultMode.Perm() != 0o600 {
			mode = info.Mode().Perm()
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	dir := filepath.Dir(path)
	temporary, err := os.CreateTemp(dir, "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer func() {
		_ = os.Remove(temporaryPath)
	}()
	if err := temporary.Chmod(mode); err != nil {
		_ = temporary.Close()
		return err
	}
	if _, err := temporary.Write(data); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporaryPath, path)
}
