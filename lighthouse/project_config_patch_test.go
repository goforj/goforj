package lighthouse

import (
	"github.com/goforj/goforj/project"
	"testing"
)

// TestConsoleSettingsPreserveWatcherControls covers saving an older dashboard form against a native watcher.
func TestConsoleSettingsPreserveWatcherControls(t *testing.T) {
	current := project.DevConfig{DownOnExit: true, Watches: []project.DevWatch{{Name: "api", Exec: "old", WorkDir: "backend", Restart: true}}}
	updates := []project.DevWatch{{Name: "api", Exec: "new"}}
	applyDevConfigUpdate(&current, devConfigUpdate{Watches: &updates})
	watch := current.Watches[0]
	if !current.DownOnExit || watch.Exec != "new" || watch.WorkDir != "backend" || !watch.Restart {
		t.Fatalf("settings save lost watcher configuration: %+v", current)
	}
}
