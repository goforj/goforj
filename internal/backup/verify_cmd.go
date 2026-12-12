package backup

import (
	"context"
	"fmt"

	"goforj.dev/internal/backupcli"
)

// VerifyCmd verifies a backup set and all referenced artifact checksums.
type VerifyCmd backupcli.VerifyCmd

// Run verifies the selected backup set.
func (c *VerifyCmd) Run() error {
	source, err := resolveBackupSource(context.Background(), c.From)
	if err != nil {
		return err
	}
	defer source.cleanup()
	if _, err := NewService().Verify(source.path); err != nil {
		return err
	}
	fmt.Println("backup verified")
	return nil
}
