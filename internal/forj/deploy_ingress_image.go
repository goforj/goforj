package forj

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"time"
)

const ingressVersion = "v0.1.0"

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
	cmd := exec.CommandContext(ctx, "docker", append(dockerArgs, "image", "load")...)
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
