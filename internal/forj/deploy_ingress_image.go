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
	"time"

	"goforj.dev/internal/compose"
)

const ingressVersion = "v0.1.0"

// The transport preview is built on the workstation. The Docker host only needs the portable bundle.
const (
	portProxyModule  = "github.com/goforj/ingress"
	portProxyVersion = "v0.1.1-0.20261225184446-55c7aad1a7a5"
	portProxySum     = "h1:CKEuhTL6/VMeezFNqCpZVugtf53VUrN5QH7j2ewSxUY="
	portProxyModSum  = "h1:K8/hUQFD3WWThBoD2u8A+PMd6wUY1X00upJxTMs6zpI="
)

// packagePortProxy cross-compiles the same native ingress for direct deployments and offline transfers.
func packagePortProxy(ctx context.Context, dir, arch string) (string, error) {
	stage, err := os.MkdirTemp(dir, ".build-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	source, err := portProxySource(ctx)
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

// portProxySource isolates the build from the Project's go.mod, workspace and replacement directives.
func portProxySource(ctx context.Context) (string, error) {
	cmd := exec.CommandContext(ctx, "go", "mod", "download", "-json", portProxyModule+"@"+portProxyVersion)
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
		return "", fmt.Errorf("cannot download GoForj Ingress. Check go mod download %s@%s", portProxyModule, portProxyVersion)
	}
	if module.Dir == "" || module.Sum != portProxySum || module.GoModSum != portProxyModSum {
		return "", fmt.Errorf("unexpected GoForj Ingress module or checksum for %s", portProxyVersion)
	}
	return module.Dir, nil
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
