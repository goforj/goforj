package deploy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"goforj.dev/internal/compose"
)

// command resolves generated Compose inputs only for operations that read them.
func (d composeDeployment) command(ctx context.Context, args []string) (*exec.Cmd, error) {
	base := []string{"compose", "--project-name", d.Project}
	if d.EnvFile == "" {
		d.EnvFile = os.DevNull
	}
	base = append(base, "--env-file", d.EnvFile)
	files := d.Files
	saved := d.savedManifest != ""
	if saved || d.generated && len(d.Migrations) > 0 {
		manifest := []byte(d.savedManifest)
		if !saved {
			raw, err := os.ReadFile(files[0])
			if err != nil {
				return nil, err
			}
			manifest = raw
		}
		resolve := compose.ResolveInputs
		if saved {
			resolve = compose.ReleaseInputs
		}
		inputs, err := resolve(manifest, d.EnvFile, d.Host != "")
		if err != nil {
			return nil, err
		}
		d.inputs = inputs
		if inputs.Manifest != "" {
			d.savedManifest = inputs.Manifest
			manifest = []byte(inputs.Manifest)
		}
		if d.controlsRuntime(args[0]) {
			d.savedManifest, err = serviceControlManifest(manifest, d.Migrations)
			if err != nil {
				return nil, err
			}
		}
	}
	if d.savedManifest != "" {
		// Compose resolves relative build and env paths from the bundle, even with -f -.
		base = append(base, "--project-directory", filepath.Dir(files[0]), "--file", "-")
		files = files[1:]
	}
	for _, file := range files {
		base = append(base, "--file", file)
	}
	return d.lifecycle(ctx, base, args)
}

// controlsRuntime prevents generated migration jobs from rerunning during ordinary starts.
func (d composeDeployment) controlsRuntime(op string) bool {
	return d.generated && len(d.Migrations) > 0 && (op == "start" || op == "restart")
}

// lifecycle keeps project selection and volume ownership under the deployment's control.
func (d composeDeployment) lifecycle(ctx context.Context, base, args []string) (*exec.Cmd, error) {
	migrate := args[0] == "deploy" && len(d.Migrations) > 0
	allRuntime := len(args) == 1 && d.controlsRuntime(args[0])
	if migrate || allRuntime || d.withdrawPorts && len(d.Files) > 1 {
		services, err := d.docker(ctx, append(base, "config", "--services")...).Output()
		if err != nil {
			return nil, fmt.Errorf("inspect deployment services: %w", err)
		}
		enabled := strings.Fields(string(services))
		if d.withdrawPorts && slices.Contains(enabled, "forj-ports") {
			return nil, errors.New("remove the forj-ports service from compose.override.yaml before withdrawing ports")
		}
		if migrate {
			return d.migrateBeforeReplace(ctx, base, enabled)
		}
		if allRuntime {
			names, err := compose.RuntimeServices(enabled, d.Migrations)
			if err != nil {
				return nil, err
			}
			args = append(args, names...)
		}
	}
	switch args[0] {
	case "up", "deploy":
		options := []string{"up", "--detach", "--wait"}
		if d.activation != nil && d.activation.imagesReady {
			options = append(options, "--no-build")
		} else if args[0] == "deploy" {
			options = append(options, "--build")
		}
		base = append(base, options...)
		args = args[1:]
	}
	return d.docker(ctx, append(base, args...)...), nil
}

// migrateBeforeReplace uses the same migration order for a portable bundle and a routed update.
func (d composeDeployment) migrateBeforeReplace(ctx context.Context, base, enabled []string) (*exec.Cmd, error) {
	plan := compose.MigrationPlan{
		Inputs:      d.inputs,
		LogsCommand: runtimePrefix(d.logsTarget) + " logs",
		Compose:     func(args ...string) *exec.Cmd { return d.docker(ctx, append(base, args...)...) },
		Docker:      func(args ...string) *exec.Cmd { return d.docker(ctx, args...) },
		Run: func(cmd *exec.Cmd) error {
			return runComposeChange(ctx, cmd, os.Stderr)
		},
	}
	if activation := d.activation; activation != nil {
		plan.ImagesReady = activation.imagesReady
		plan.ShowLogs = activation.verbose
		plan.Run = func(cmd *exec.Cmd) error { return activateDeployment(ctx, cmd, activation.verbose) }
	}
	args, err := plan.Prepare(d.Migrations, enabled)
	if err != nil {
		return nil, err
	}
	return plan.Compose(args...), nil
}
