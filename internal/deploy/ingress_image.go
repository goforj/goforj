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

// ingressModule pins each module independently because Go omits nested modules from source archives.
type ingressModule struct {
	path, version, sum, modSum string
}

// Keep the HTTPS and transport builds on one revision until there is a native release.
var nativeIngress = ingressModule{
	path:    "github.com/goforj/ingress",
	version: "v0.1.1-0.20261229023119-5e4b50079f41",
	sum:     "h1:xTCJtToyYe+PEm865t50C8BtbbFVUhOJGPHKdmpw75o=",
	modSum:  "h1:+HmuhSdsl3E4YqyS4TzlhP6IyRBwIM7EjIGlv/luL/Y=",
}

var pooledIngress = ingressModule{
	path:    "github.com/goforj/ingress/pooled",
	version: "v0.0.0-20261229023119-5e4b50079f41",
	sum:     "h1:r+ycVtwfsG86mDtRE3FlpVeMH9oUlwgPUb6KrgmmJeg=",
	modSum:  "h1:sOT1+dRj9M+zurOxASHniSb6y3pGnfqGhGnGaCoUj2Y=",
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
ENV INGRESS_ENGINE=go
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

// buildNativeIngress uses the pinned project's Docker targets, including their CA roots for ACME.
func buildNativeIngress(ctx context.Context, dockerArgs []string, arch, target string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	deploymentProgress.Actionf("Building %s GoForj Ingress preview for linux/%s", target, arch)
	source, err := nativeIngress.download(ctx)
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "forj-ingress-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	if target == "pooled" {
		pooled, err := pooledIngress.download(ctx)
		if err != nil {
			return "", err
		}
		// Recreate the pinned Go workspace without modifying either read-only module cache entry.
		staging := filepath.Join(dir, "src")
		if err := os.CopyFS(staging, os.DirFS(source)); err != nil {
			return "", fmt.Errorf("stage ingress source: %w", err)
		}
		if err := os.CopyFS(filepath.Join(staging, "pooled"), os.DirFS(pooled)); err != nil {
			return "", fmt.Errorf("stage pooled ingress module: %w", err)
		}
		source = staging
	}

	// Concurrent Projects can bootstrap the same host. Never resolve a mutable tag after building.
	path := filepath.Join(dir, "image.id")
	if _, err := proxyDocker(ctx, dockerArgs, "build", "--target", target, "--platform", "linux/"+arch, "--iidfile", path, source); err != nil {
		return "", fmt.Errorf("build %s GoForj Ingress: %w", target, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read %s ingress image ID: %w", target, err)
	}
	id := strings.TrimSpace(string(raw))
	digest, ok := strings.CutPrefix(id, "sha256:")
	if !ok || !validDockerID(digest) {
		return "", fmt.Errorf("Docker returned an invalid %s ingress image ID", target)
	}
	return id, nil
}
