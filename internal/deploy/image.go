package deploy

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// transferFiles excludes historical binaries and lists shared migration builds only once.
func (p deploymentPlan) transferFiles() []string {
	files := []string{".env", "compose.yaml", "forj.deploy.yml"}
	if p.override {
		files = append(files, "compose.override.yaml")
	}
	var builds []string
	for _, svc := range p.Services {
		if build, ok := svc["build"].(string); ok {
			builds = append(builds, strings.TrimPrefix(build, "./"))
		}
	}
	slices.Sort(builds)
	return append(files, slices.Compact(builds)...)
}

// unreferencedBuilds only reports generated directories outside the transfer and both saved releases.
// Never recommend cleanup when the checkout's history is unreadable.
func unreferencedBuilds(files []string) []string {
	history, err := readDeploymentHistory()
	if err != nil {
		return nil
	}
	entries, err := os.ReadDir(deploymentDir)
	if err != nil {
		return nil
	}
	var unused []string
	for _, entry := range entries {
		name := entry.Name()
		id, ok := strings.CutPrefix(name, "image-")
		if !entry.IsDir() || !ok || !validDockerID(id) || slices.Contains(files, name) {
			continue
		}
		if !strings.Contains(history.Active.Manifest, name) && !strings.Contains(history.Previous.Manifest, name) {
			unused = append(unused, name)
		}
	}
	return unused
}

// packageDeploymentApp stages a complete image context before changing the active Compose file.
func packageDeploymentApp(ctx context.Context, dir, name, arch, source, buildPath string) (string, error) {
	stage, err := os.MkdirTemp(dir, ".build-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	executable, err := os.Executable()
	if err != nil {
		return "", err
	}
	contextDir := filepath.Join(stage, "context")
	if err := os.Mkdir(contextDir, 0700); err != nil {
		return "", err
	}
	binary, err := filepath.Abs(filepath.Join(stage, "app"))
	if err != nil {
		return "", err
	}
	// Explicit selection also works for Apps named after CLI commands such as deploy.
	cmd := exec.CommandContext(ctx, executable, "--", name, "build", "-o", binary, "-trimpath", "-buildvcs=false", "-tags=timetzdata")
	cmd.Dir = source
	cmd.Env = append(cmd.Environ(), "PATH="+buildPath, "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0")
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("build %s: %w", name, err)
	}
	// Keep the chmod layer out of the final image without requiring BuildKit's COPY --chmod.
	const dockerfile = `FROM alpine:3.23 AS runtime
RUN mkdir -p /data/_data/sqlite /data/storage && chown -R 65532:65532 /data
WORKDIR /data

FROM runtime AS executable
COPY app /app
RUN chmod 0555 /app

FROM runtime
COPY --from=executable /app /app
USER 65532:65532
ENTRYPOINT ["/app"]
`
	return stageDeploymentImage(dir, contextDir, binary, dockerfile)
}

// stageDeploymentImage identifies a portable context by both the binary and its runtime instructions.
func stageDeploymentImage(dir, contextDir, binary, dockerfile string) (string, error) {
	if err := os.Rename(binary, filepath.Join(contextDir, "app")); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(contextDir, "Dockerfile"), []byte(dockerfile), 0644); err != nil {
		return "", err
	}
	image, _, err := deploymentImageName(contextDir, "")
	if err != nil {
		return "", err
	}
	if err := installDeploymentImage(contextDir, filepath.Join(dir, image)); err != nil {
		return "", err
	}
	return "./" + image, nil
}

// deploymentImageName hashes the Dockerfile and binary in release order. A partial
// restore can borrow missing files from staging for verification before any writes.
func deploymentImageName(dir, staging string) (string, []string, error) {
	digest := sha256.New()
	var missing []string
	for _, name := range []string{"Dockerfile", "app"} {
		path := filepath.Join(dir, name)
		info, err := os.Lstat(path)
		if os.IsNotExist(err) && staging != "" {
			missing = append(missing, name)
			path = filepath.Join(staging, name)
			info, err = os.Lstat(path)
		}
		if err != nil {
			return "", nil, err
		}
		if !info.Mode().IsRegular() || info.Size() == 0 {
			return "", nil, fmt.Errorf("expected a nonempty regular file at %s", path)
		}
		file, err := os.Open(path)
		if err != nil {
			return "", nil, err
		}
		_, err = io.Copy(digest, file)
		file.Close()
		if err != nil {
			return "", nil, err
		}
	}
	return fmt.Sprintf("image-%x", digest.Sum(nil)), missing, nil
}

// installDeploymentImage preserves intact releases and repairs only missing build inputs.
func installDeploymentImage(staging, dest string) error {
	info, err := os.Lstat(dest)
	if os.IsNotExist(err) {
		return os.Rename(staging, dest)
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("expected an image directory at %s. Move it aside and retry", dest)
	}
	image, missing, err := deploymentImageName(dest, staging)
	if err != nil {
		return fmt.Errorf("cannot reuse %s. Move the directory aside and retry: %w", dest, err)
	}
	if image != filepath.Base(dest) {
		return fmt.Errorf("the build files in %s have changed. Move the directory aside and retry", dest)
	}
	for _, name := range missing {
		if err := os.Rename(filepath.Join(staging, name), filepath.Join(dest, name)); err != nil {
			return err
		}
	}
	return nil
}
