package forj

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

// The HTTPS and transport previews share one source pin until there is a native release.
const (
	nativeIngressModule  = "github.com/goforj/ingress"
	nativeIngressVersion = "v0.1.1-0.20261225184446-55c7aad1a7a5"
	nativeIngressSum     = "h1:CKEuhTL6/VMeezFNqCpZVugtf53VUrN5QH7j2ewSxUY="
	nativeIngressModSum  = "h1:K8/hUQFD3WWThBoD2u8A+PMd6wUY1X00upJxTMs6zpI="
)

// packagePortProxy cross-compiles the same native ingress for direct deployments and offline transfers.
func packagePortProxy(ctx context.Context, dir, arch string) (string, error) {
	stage, err := os.MkdirTemp(dir, ".build-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	source, err := nativeIngressSource(ctx)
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

// nativeIngressSource isolates the build from the Project's go.mod, workspace and replacement directives.
func nativeIngressSource(ctx context.Context) (string, error) {
	cmd := exec.CommandContext(ctx, "go", "mod", "download", "-json", nativeIngressModule+"@"+nativeIngressVersion)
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
		return "", fmt.Errorf("cannot download GoForj Ingress. Check go mod download %s@%s", nativeIngressModule, nativeIngressVersion)
	}
	if module.Dir == "" || module.Sum != nativeIngressSum || module.GoModSum != nativeIngressModSum {
		return "", fmt.Errorf("unexpected GoForj Ingress module or checksum for %s", nativeIngressVersion)
	}
	return module.Dir, nil
}

// buildNativeIngress uses the pinned project's native target, including its CA roots for ACME.
func buildNativeIngress(ctx context.Context, dockerArgs []string, arch string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	deploymentProgress.Actionf("Building native GoForj Ingress preview for linux/%s", arch)
	source, err := nativeIngressSource(ctx)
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
	if _, err := proxyDocker(ctx, dockerArgs, "build", "--target", "native", "--platform", "linux/"+arch, "--iidfile", path, source); err != nil {
		return "", fmt.Errorf("build native GoForj Ingress: %w", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read native ingress image ID: %w", err)
	}
	id := strings.TrimSpace(string(raw))
	digest, ok := strings.CutPrefix(id, "sha256:")
	if !ok || !validDockerID(digest) {
		return "", fmt.Errorf("Docker returned an invalid native ingress image ID")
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
