//go:build aix || linux || solaris

package deploy

import (
	"os"

	"golang.org/x/sys/unix"
)

// flushConsoleInput discards queued keystrokes without discarding terminal output.
func flushConsoleInput(in *os.File) error {
	return unix.IoctlSetInt(int(in.Fd()), unix.TCFLSH, unix.TCIFLUSH)
}
