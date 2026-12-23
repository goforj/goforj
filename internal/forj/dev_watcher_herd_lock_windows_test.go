//go:build watcherstress && windows

package forj

import (
	"os"

	"golang.org/x/sys/windows"
)

// acquireDevWatcherBuildHerdStateLock keeps a stable file because Windows can
// deny recreating a directory while another process finishes removing it.
func acquireDevWatcherBuildHerdStateLock(path string) (func(), error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	handle := windows.Handle(file.Fd())
	var offset windows.Overlapped
	if err := windows.LockFileEx(handle, windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &offset); err != nil {
		_ = file.Close()
		return nil, err
	}
	return func() {
		_ = windows.UnlockFileEx(handle, 0, 1, 0, &offset)
		_ = file.Close()
	}, nil
}
