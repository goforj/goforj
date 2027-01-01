package targets

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

// fileIdentity pins a Windows checkout to a specific directory even when a path is reused.
func fileIdentity(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	var id windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &id); err != nil {
		return "", err
	}
	return fmt.Sprintf("%d:%d:%d:%d", id.VolumeSerialNumber, id.FileIndexHigh, id.FileIndexLow, id.CreationTime.Nanoseconds()), nil
}
