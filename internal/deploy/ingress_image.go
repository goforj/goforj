package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"goforj.dev/internal/compose"
)

const ingressVersion = "v0.1.0"

// ingressModule pins each module independently because Go omits nested modules from source archives.
type ingressModule struct {
	path, version, sum, modSum string
}

// Keep the HTTPS and transport builds on one revision until there is a native release.
var nativeIngress = ingressModule{
	path:    "github.com/goforj/ingress",
	version: "v0.1.1-0.20261225184446-55c7aad1a7a5",
	sum:     "h1:CKEuhTL6/VMeezFNqCpZVugtf53VUrN5QH7j2ewSxUY=",
	modSum:  "h1:K8/hUQFD3WWThBoD2u8A+PMd6wUY1X00upJxTMs6zpI=",
}

var pooledIngress = ingressModule{
	path:    "github.com/goforj/ingress/pooled",
	version: "v0.0.0-20261225184446-55c7aad1a7a5",
	sum:     "h1:JP9xqwop2WPLQJsMaNNS7c9PZRvlldJmXU3o4DfqhhA=",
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

// installIngressImage uses the public release archives so the Docker host needs no registry login.
func installIngressImage(ctx context.Context, dockerArgs []string, arch string) error {
	digest := map[string]string{
		"amd64": "19b200ae8d654c6ef0287a9afdcf015a3a7b0665023b5b8f7b536715b2ac656a",
		"arm64": "0eb6abf6bdd69fcd20a96d24896e843acddf43fe278d676e01e66f8948168ee1",
	}[arch]
	if digest == "" {
		return fmt.Errorf("unsupported ingress architecture %q", arch)
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	deploymentProgress.Actionf("Installing GoForj Ingress %s for linux/%s", ingressVersion, arch)
	url := "https://github.com/goforj/ingress/releases/download/" + ingressVersion + "/ingress-" + arch + ".tar.gz"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("download ingress: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download ingress: %s", resp.Status)
	}
	file, err := os.CreateTemp("", "forj-ingress-*.tar.gz")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err := verifyIngressArchive(file, resp.Body, digest); err != nil {
		return err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	cmd := compose.Docker(ctx, dockerArgs, "image", "load")
	cmd.Stdin = file
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("load ingress: %w: %s", err, out)
	}
	return nil
}

// verifyIngressArchive checks the release before any bytes reach the Docker daemon.
func verifyIngressArchive(dst io.Writer, src io.Reader, digest string) error {
	hash := sha256.New()
	if _, err := io.Copy(io.MultiWriter(dst, hash), io.LimitReader(src, 64<<20)); err != nil {
		return err
	}
	if fmt.Sprintf("%x", hash.Sum(nil)) != digest {
		return fmt.Errorf("ingress archive checksum mismatch for %s", ingressVersion)
	}
	return nil
}
