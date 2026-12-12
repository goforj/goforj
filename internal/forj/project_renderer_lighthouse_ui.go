package forj

import (
	"fmt"
	"os"
)

// inspectLighthouseLayout protects owner edits before switching an existing Project to the framework runtime.
func (w *projectRenderWorkspace) inspectLighthouseLayout() error {
	// These files predate generated ownership markers and can contain custom operator commands.
	for _, path := range []string{
		"internal/http/lighthouse.go",
		"internal/jobs/benchmark_run_cmd.go",
		"internal/jobs/benchmark_system.go",
		"internal/jobs/lighthouse.go",
		"internal/jobs/lighthouse_benchmark.go",
		"internal/jobs/lighthouse_queue.go",
		"internal/lighthouse",
		"internal/schedules/lighthouse.go",
	} {
		if _, err := os.Lstat(w.path(path)); err == nil {
			return fmt.Errorf("archive %s outside the Project before rendering the framework Lighthouse runtime; see docs/upgrades/lighthouse-ui.md in GoForj", path)
		} else if !os.IsNotExist(err) {
			return w.logicalError(err)
		}
	}
	exists, err := w.exists("internal/http/lighthouse-ui")
	w.customLighthouseDashboard = exists
	return err
}
