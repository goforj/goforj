package build

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"goforj.dev/internal/commanddiag"
	"goforj.dev/internal/coredeps"
)

// InstallWire uses the generated App's Wire version for isolated render and deployment builds.
func InstallWire(ctx context.Context, toolDir string) (string, error) {
	const module = "github.com/goforj/wire"
	target := module + "/cmd/wire@" + coredeps.MustVersionFor(module)
	install := exec.CommandContext(ctx, "go", "install", target)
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
