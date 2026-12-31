package deploy

import (
	"context"
	"fmt"
	"math"
	"time"

	"goforj.dev/project"
	"gopkg.in/yaml.v3"
)

const (
	defaultAppShutdown = 30 * time.Second
	appExitMargin      = 5 * time.Second
	defaultAppGrace    = 2*defaultAppShutdown + appExitMargin
)

// appStopGracePeriod covers the role drain and the subsequent App lifecycle
// cleanup. Each gets its own shutdown budget. Docker uses whole seconds.
func appStopGracePeriod(name string, settings map[string]string) string {
	const key = "APP_SHUTDOWN_TIMEOUT"
	raw := settings[key]
	if prefix := project.AppEnvironmentPrefix(name); prefix != "" {
		if value, ok := settings[prefix+"_"+key]; ok {
			raw = value
		}
	}
	budget, err := time.ParseDuration(raw)
	if err != nil || budget <= 0 {
		budget = defaultAppShutdown
	}
	return fmt.Sprintf("%ds", int64(math.Ceil(2*budget.Seconds()+appExitMargin.Seconds())))
}

// handoffStopTimeout reads the candidate's actual Docker policy. A previous
// rollout can leave a temporary App with different settings than today's plan.
func handoffStopTimeout(ctx context.Context, args []string, id string) (time.Duration, error) {
	const margin = 15 * time.Second
	probe, cancel := context.WithTimeout(ctx, margin)
	defer cancel()
	raw, err := proxyDocker(probe, args, "container", "inspect", "--format", `{{if .Config.StopTimeout}}{{.Config.StopTimeout}}{{end}}`, id)
	if err != nil {
		return 0, err
	}
	if raw == "" {
		return defaultAppGrace + margin, nil
	}
	grace, err := time.ParseDuration(raw + "s")
	if err != nil || grace < 0 {
		return 0, fmt.Errorf("invalid Docker stop timeout for the temporary App %s", id)
	}
	return min(grace, math.MaxInt64-margin) + margin, nil
}

// recoveryTimeout preserves the normal three-minute recovery window and
// extends it for Apps configured to drain longer than the generated default.
func (r deploymentRelease) recoveryTimeout() time.Duration {
	const baseline = 3 * time.Minute
	var manifest releaseManifest
	if yaml.Unmarshal([]byte(r.Manifest), &manifest) != nil {
		return baseline
	}
	grace := defaultAppGrace
	for _, service := range manifest.Services {
		grace = max(grace, service.StopGracePeriod)
	}
	return baseline + min(grace-defaultAppGrace, math.MaxInt64-baseline)
}
