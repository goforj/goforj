package targets

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// fileIdentity includes birth time where available because a deleted checkout's inode can be reused immediately.
func fileIdentity(path string) (string, error) {
	var st unix.Statx_t
	err := unix.Statx(unix.AT_FDCWD, path, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_INO|unix.STATX_BTIME, &st)
	if err == nil && st.Mask&unix.STATX_INO != 0 {
		return fmt.Sprintf("%d:%d:%d:%d:%d", st.Dev_major, st.Dev_minor, st.Ino, st.Btime.Sec, st.Btime.Nsec), nil
	}
	if err != nil && err != unix.ENOSYS && err != unix.EPERM {
		return "", err
	}
	var legacy unix.Stat_t
	if err := unix.Lstat(path, &legacy); err != nil {
		return "", err
	}
	return fmt.Sprintf("%d:%d", legacy.Dev, legacy.Ino), nil
}
