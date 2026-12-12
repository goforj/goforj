package backup

import (
	"fmt"
	"time"

	"goforj.dev/internal/backupcli"
)

// StatusCmd reports the freshness of the newest local backup.
type StatusCmd backupcli.StatusCmd

// Run prints the newest local backup status.
func (c *StatusCmd) Run() error {
	status, err := ReadStatus(c.Path, time.Now().UTC())
	if err != nil {
		return err
	}
	fmt.Println(FormatStatus(status))
	return nil
}
