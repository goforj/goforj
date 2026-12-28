//go:build darwin || dragonfly || freebsd || netbsd || openbsd

package deploy

import (
	"os"

	"golang.org/x/sys/unix"
)

// flushConsoleInput discards queued keystrokes without discarding terminal output.
func flushConsoleInput(in *os.File) error {
	return unix.IoctlSetPointerInt(int(in.Fd()), unix.TIOCFLUSH, 1)
}
