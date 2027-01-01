package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// ingressModule pins the source and module manifest used for every managed ingress build.
type ingressModule struct {
	path, version, sum, modSum string
}

// nativeIngress keeps HTTPS and transport builds on the same verified source revision.
var nativeIngress = ingressModule{
	path:    "github.com/goforj/ingress",
	version: "v0.3.0",
	sum:     "h1:SdI9NRQPfYtgVmvxNmHY7iO3WGV0q0lYQ4KuVVbnu/I=",
	modSum:  "h1:64+bwrQ280aO+AgsakHLIMUOoooqP5PCm5pHbgwBKQs=",
}

// packagePortProxy cross-compiles the same native ingress for direct deployments and offline transfers.
func packagePortProxy(ctx context.Context, dir, arch string) (string, error) {
	stage, err := os.MkdirTemp(dir, ".build-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	source, err := nativeIngress.download(ctx)
	if err != nil {
		return "", err
	}
	binary, err := filepath.Abs(filepath.Join(stage, "ingress"))
	if err != nil {
		return "", err
	}
	build := exec.CommandContext(ctx, "go", "build", "-mod=readonly", "-trimpath", "-buildvcs=false", "-ldflags=-s -w", "-o", binary, ".")
	build.Dir = source
	build.Env = append(build.Environ(), "GOWORK=off", "GOFLAGS=", "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0")
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		return "", fmt.Errorf("build GoForj Ingress for linux/%s: %w", arch, err)
	}
	contextDir := filepath.Join(stage, "context")
	if err := os.Mkdir(contextDir, 0700); err != nil {
		return "", err
	}
	// A private workstation umask must not prevent the container's unprivileged user from executing the binary.
	const dockerfile = `FROM scratch
COPY --chmod=0555 app /ingress
USER 65532:65532
STOPSIGNAL SIGQUIT
HEALTHCHECK --interval=3s --timeout=2s --retries=5 CMD ["/ingress","health"]
ENTRYPOINT ["/ingress"]
`
	return stageDeploymentImage(dir, contextDir, binary, dockerfile)
}

// download isolates the build from the Project's go.mod, workspace and replacement directives.
func (m ingressModule) download(ctx context.Context) (string, error) {
	ref := m.path + "@" + m.version
	cmd := exec.CommandContext(ctx, "go", "mod", "download", "-json", ref)
	cmd.Dir = os.TempDir()
	cmd.Env = append(cmd.Environ(), "GOWORK=off", "GOFLAGS=")
	raw, err := cmd.Output()
	var module struct {
		Dir, Sum, GoModSum, Error string
	}
	if json.Unmarshal(raw, &module) != nil || err != nil {
		if module.Error != "" {
			return "", fmt.Errorf("download GoForj Ingress: %s", module.Error)
		}
		return "", fmt.Errorf("cannot download GoForj Ingress. Check go mod download %s", ref)
	}
	if module.Dir == "" || module.Sum != m.sum || module.GoModSum != m.modSum {
		return "", fmt.Errorf("unexpected GoForj Ingress module or checksum for %s", ref)
	}
	return module.Dir, nil
}

// buildNativeIngress builds the pinned Dockerfile, including its CA roots for ACME.
func buildNativeIngress(ctx context.Context, dockerArgs []string, arch string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	deploymentProgress.Actionf("Building GoForj Ingress for linux/%s", arch)
	source, err := nativeIngress.download(ctx)
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "forj-ingress-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)

	// Concurrent Projects can bootstrap the same host. Never resolve a mutable tag after building.
	path := filepath.Join(dir, "image.id")
	if _, err := proxyDockerChange(ctx, dockerArgs, "build", "--platform", "linux/"+arch, "--iidfile", path, source); err != nil {
		return "", fmt.Errorf("build GoForj Ingress: %w", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read ingress image ID: %w", err)
	}
	id := strings.TrimSpace(string(raw))
	digest, ok := strings.CutPrefix(id, "sha256:")
	if !ok || !validDockerID(digest) {
		return "", fmt.Errorf("Docker returned an invalid ingress image ID")
	}
	return id, nil
}
