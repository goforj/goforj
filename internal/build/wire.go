package build

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"goforj.dev/internal/commanddiag"
)

// WireInstallCommand keeps the version identical for development and isolated builds.
func WireInstallCommand(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "go", "install", wireInstallTarget)
}

// InstallWire installs the pinned host tool in a caller-owned directory for the duration of a build.
func InstallWire(ctx context.Context, toolDir string) (string, error) {
	install := WireInstallCommand(ctx)
	install.Env = os.Environ()
	install.Env = append(install.Env, "GOBIN="+toolDir)
	if out, err := install.CombinedOutput(); err != nil {
		return "", commanddiag.Wrap("wire install", err, string(out))
	}
	wirePath, err := exec.LookPath(filepath.Join(toolDir, "wire"))
	if err != nil {
		return "", fmt.Errorf("wire install: locate binary after install: %w", err)
	}
	return wirePath, nil
}
