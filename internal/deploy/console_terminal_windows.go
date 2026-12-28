package deploy

import (
	"os"

	"golang.org/x/sys/windows"
)

// flushConsoleInput discards queued keystrokes without discarding terminal output.
func flushConsoleInput(in *os.File) error {
	return windows.FlushConsoleInputBuffer(windows.Handle(in.Fd()))
}
