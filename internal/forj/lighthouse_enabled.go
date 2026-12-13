package forj

import "goforj.dev/env/v3"

// Enabled returns true if the lighthouse features are enabled.
func Enabled() bool {
	return env.Get("LIGHTHOUSE_ENABLED", true)
}
