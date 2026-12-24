package forj

import (
	"context"
	"errors"
	"fmt"
	"os"

	"goforj.dev/internal/provision"
)

// verifiedDocker checks the daemon before a saved release is used for inspection or changes.
// Docker contexts and SSH aliases can point at a different server between invocations.
func (t deploymentTarget) verifiedDocker(ctx context.Context, release deploymentRelease) ([]string, error) {
	if t.Project == "" || t.Project != release.Project {
		return nil, errors.New("no matching release in this checkout, run forj deploy first")
	}
	var args []string
	if t.Host != "" {
		if _, err := provision.SSHArgs(t.Host); err != nil {
			return nil, err
		}
		args = []string{"--host", "ssh://" + t.Host}
	}
	id, err := proxyDocker(ctx, args, "info", "--format", "{{.ID}}")
	if err != nil {
		return nil, err
	}
	if id == "" || id != release.Daemon {
		return nil, errors.New("Docker daemon differs from the saved deployment")
	}
	return args, nil
}

// verifyListenerTarget prevents unattended events from treating a render-only checkout as a deployment.
func verifyListenerTarget(ctx context.Context) error {
	if _, err := os.Stat(deploymentDir + "/.env"); err != nil {
		return fmt.Errorf("run forj deploy first in the dedicated checkout: %w", err)
	}
	target, err := deploymentDestination()
	if err != nil {
		return err
	}
	history, err := readDeploymentHistory()
	if err != nil {
		return err
	}
	_, err = target.verifiedDocker(ctx, history.Active)
	return err
}
