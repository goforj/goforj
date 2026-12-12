package coredeps

import (
	"testing"

	"goforj.dev/project"
)

// TestNotificationModulesAreGated pins only enabled notification Projects without increasing Go requirements.
func TestNotificationModulesAreGated(t *testing.T) {
	assertModulesGated(t, project.Components{}, project.Components{Notification: true}, []string{"goforj.dev/notification"})
	if MustVersionFor("goforj.dev/notification") != "v0.2.0" {
		t.Fatal("notification release pin drifted")
	}
}
