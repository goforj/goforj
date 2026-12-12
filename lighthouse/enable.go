package lighthouse

import "goforj.dev/env/v2"

// Enabled indicates if the dev console is enabled.
func Enabled() bool { return env.GetBool("LIGHTHOUSE_ENABLED", "true") }
