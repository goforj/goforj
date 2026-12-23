//go:build watcherstress && !windows

package forj

import (
	"fmt"
	"os"
	"time"
)

// acquireDevWatcherBuildHerdStateLock serializes phase updates from independent helper processes.
func acquireDevWatcherBuildHerdStateLock(path string) (func(), error) {
	deadline := time.Now().Add(devWatcherBuildHerdTimeout)
	for {
		err := os.Mkdir(path, 0o700)
		if err == nil {
			return func() { _ = os.Remove(path) }, nil
		}
		if !os.IsExist(err) {
			return nil, err
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("acquire build-herd state lock: timed out")
		}
		timer := time.NewTimer(time.Millisecond)
		<-timer.C
	}
}
