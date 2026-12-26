package build

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"goforj.dev/internal/commanddiag"
)

// WireInstallTarget keeps rendering, development and deployment on the same Wire version.
const WireInstallTarget = "github.com/goforj/wire/cmd/wire@v1.4.0"

// InstallWire installs the pinned host tool in a caller-owned directory for the duration of a build.
func InstallWire(ctx context.Context, toolDir string) (string, error) {
	install := exec.CommandContext(ctx, "go", "install", WireInstallTarget)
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
