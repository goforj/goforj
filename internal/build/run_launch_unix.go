//go:build darwin || linux

package build

import (
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// leaseLaunchDir keeps macOS from paying first-launch costs on a new path
// for every invocation. A competing process can use its own temporary path.
func leaseLaunchDir(cache string) (string, *os.File) {
	dir := filepath.Join(filepath.Dir(cache), ".launch")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", nil
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return "", nil
	}
	const flags = os.O_CREATE | os.O_RDWR | unix.O_NONBLOCK | unix.O_NOFOLLOW
	lock, err := os.OpenFile(filepath.Join(dir, ".lock"), flags, 0o600)
	if err != nil {
		return "", nil
	}
	if unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		_ = lock.Close()
		return "", nil
	}
	return dir, lock
}

// executableStamp identifies a file even across atomic replacement or restored mtimes.
func executableStamp(path string) string {
	var st unix.Stat_t
	if unix.Lstat(path, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG {
		return ""
	}
	return fmt.Sprintf("%d/%d/%d/%d/%d/%d", st.Dev, st.Ino, st.Mode, st.Size, st.Mtim.Nano(), st.Ctim.Nano())
}
