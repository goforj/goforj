package deploy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"time"

	"goforj.dev/internal/compose"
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

// recoveryContext extends both rollback and automatic restoration for the
// outgoing release. Only a custom stop policy needs Compose interpolation.
func (r deploymentRelease) recoveryContext(ctx context.Context, args []string) (context.Context, context.CancelFunc, error) {
	override, err := optionalInput(filepath.Join(r.work.directory(), "compose.override.yaml"))
	if err != nil {
		return nil, nil, err
	}
	manifest := []byte(r.Manifest)
	custom := bytes.Contains(override, []byte("stop_grace_period"))
	if custom {
		manifest, err = r.resolvedStopPolicy(ctx, args)
		if err != nil {
			return nil, nil, fmt.Errorf("resolve saved Compose stop grace: %w", err)
		}
	}
	// Older generated descriptors can omit the policy. Never guess when
	// Compose was explicitly asked to resolve an operator's custom value.
	timeout, err := recoveryTimeout(manifest)
	if custom && err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	return ctx, cancel, nil
}

// resolvedStopPolicy lets Compose merge saved values and override tags. Its
// output can contain credentials, so keep both streams out of diagnostics.
func (r deploymentRelease) resolvedStopPolicy(ctx context.Context, args []string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	dir := r.work.directory()
	inputs, err := compose.ReleaseInputs([]byte(r.Manifest), filepath.Join(dir, ".env"), len(args) > 0)
	if err != nil {
		return nil, err
	}
	cmd := compose.Docker(ctx, args, "compose", "--project-name", r.Project, "--env-file", ".env",
		"--file", "-", "--file", "compose.override.yaml", "config")
	cmd.Dir, cmd.Env = dir, inputs.Env
	manifest := r.Manifest
	if inputs.Manifest != "" {
		manifest = inputs.Manifest
	}
	cmd.Stdin = strings.NewReader(manifest)
	return cmd.Output()
}

// recoveryTimeout reserves the usual three minutes plus any additional
// drain time. Compose normalizes build paths into objects, so read only grace.
func recoveryTimeout(data []byte) (time.Duration, error) {
	const baseline = 3 * time.Minute
	var manifest struct {
		Services map[string]struct {
			StopGracePeriod time.Duration `yaml:"stop_grace_period"`
		}
	}
	if err := yaml.Unmarshal(data, &manifest); err != nil || len(manifest.Services) == 0 {
		return baseline, errors.New("cannot read stop grace from the saved Compose configuration")
	}
	grace := defaultAppGrace
	for _, service := range manifest.Services {
		grace = max(grace, service.StopGracePeriod)
	}
	return baseline + min(grace-defaultAppGrace, math.MaxInt64-baseline), nil
}
