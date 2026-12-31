package deploy

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"goforj.dev/internal/atomicfile"
)

const (
	deliveryInProgress = "deploying\n"
	deliveryHandled    = "handled\n"
)

// prepareDeliveryDirectory persists the queue and its ancestors before requests can be accepted.
func prepareDeliveryDirectory(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	// queueDirectory is relative to the checkout. Its parents outside the
	// checkout need no writes or directory handles.
	for path := filepath.Clean(dir); ; path = filepath.Dir(path) {
		if err := syncDeliveryDirectory(path); err != nil {
			return fmt.Errorf("prepare deployment queue: %w", err)
		}
		if filepath.Dir(path) == path {
			return nil
		}
	}
}

// syncDeliveryDirectory makes namespace changes durable on Linux and macOS.
// Windows cannot flush directories through os.File.Sync. The listener reports
// that weaker power-loss guarantee at startup while still flushing each file.
func syncDeliveryDirectory(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	file, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(file.Sync(), file.Close())
}

// acceptDeliveryMarker also syncs existing markers so concurrent redeliveries
// cannot acknowledge another request's unfinished creation.
func acceptDeliveryMarker(path string) (created, pending bool, err error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	created = err == nil
	if os.IsExist(err) {
		info, statErr := os.Lstat(path)
		if statErr != nil {
			return false, false, statErr
		}
		if !info.Mode().IsRegular() {
			return false, false, fmt.Errorf("invalid delivery marker %s", path)
		}
		file, err = os.OpenFile(path, os.O_WRONLY, 0600)
	}
	if err != nil {
		return false, false, err
	}
	info, statErr := file.Stat()
	if err := errors.Join(statErr, file.Sync(), file.Close()); err != nil {
		return created, false, err
	}
	if err := syncDeliveryDirectory(filepath.Dir(path)); err != nil {
		return created, false, err
	}
	return created, info.Size() == 0, nil
}

// writeDeliveryMarker persists claims before commands and results before the next delivery.
func writeDeliveryMarker(path, state string) error {
	if err := atomicfile.Write(path, []byte(state), 0600); err != nil {
		return err
	}
	return syncDeliveryDirectory(filepath.Dir(path))
}

// readDeliveryMarker compares the existing format exactly and bounds reads of damaged files.
func readDeliveryMarker(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("invalid delivery marker %s", path)
	}
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	data, readErr := io.ReadAll(io.LimitReader(file, int64(max(len(deliveryInProgress), len(deliveryHandled))+1)))
	if err := errors.Join(readErr, file.Close()); err != nil {
		return "", err
	}
	return string(data), nil
}
