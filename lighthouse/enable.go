package lighthouse

import "goforj.dev/env/v3"

// Enabled indicates if the dev console is enabled.
func Enabled() bool { return env.Get("LIGHTHOUSE_ENABLED", true) }
