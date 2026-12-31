package targets

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// fileIdentity uses stable filesystem metadata so creating files never changes a selection.
func fileIdentity(path string) (string, error) {
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return "", err
	}
	return fmt.Sprintf("%d:%d:%d", st.Dev, st.Ino, st.Btim.Nano()), nil
}
