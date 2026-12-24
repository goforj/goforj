package ormtool

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
)

// StampPath identifies a single package within the current dev session.
func StampPath(session, dir string) string {
	// The watcher and build subprocess may reach the same checkout through
	// different paths, such as /tmp and /private/tmp on macOS.
	if canonical, err := filepath.EvalSymlinks(dir); err == nil {
		dir = canonical
	}
	return filepath.Join(session, fmt.Sprintf("%x.sum", sha256.Sum256([]byte(dir))))
}

// CurrentOutput checks the output half of the package stamp. A missing file
// matches only when the generator removed the last binding in the package.
func CurrentOutput(path string) bool {
	session := os.Getenv(SessionEnv)
	if session == "" {
		return false
	}
	stamp, err := os.ReadFile(StampPath(session, filepath.Dir(path)))
	if err != nil || len(stamp) != 2*sha256.Size {
		return false
	}
	data, err := os.ReadFile(path)
	if (err != nil && !os.IsNotExist(err)) || (err == nil && len(data) == 0) {
		return false
	}
	sum := sha256.Sum256(data)
	return bytes.Equal(stamp[sha256.Size:], sum[:])
}
