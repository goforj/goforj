//go:build unix && !darwin && !linux

package targets

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// fileIdentity avoids using modification times that change with ordinary work.
func fileIdentity(path string) (string, error) {
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return "", err
	}
	return fmt.Sprintf("%d:%d", st.Dev, st.Ino), nil
}
