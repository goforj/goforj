package forj

import (
	"fmt"
	"os"
)

// inspectLighthouseLayout protects owner edits before switching an existing Project to the framework runtime.
func (w *projectRenderWorkspace) inspectLighthouseLayout() error {
	const legacy = "internal/lighthouse"
	if _, err := os.Lstat(w.path(legacy)); err == nil {
		return fmt.Errorf("archive %s outside the Project before rendering the framework Lighthouse runtime; see docs/upgrades/lighthouse-ui.md in GoForj", legacy)
	} else if !os.IsNotExist(err) {
		return err
	}
	exists, err := w.exists("internal/http/lighthouse-ui")
	w.customLighthouseDashboard = exists
	return err
}
