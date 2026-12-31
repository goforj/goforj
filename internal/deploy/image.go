package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"goforj.dev/internal/build"
	"goforj.dev/internal/compose"
	"gopkg.in/yaml.v3"
)

const artifactLabel = "dev.goforj.artifact"

// serviceImage ties a Compose service to a private build tag during startup,
// HTTPS handoff, image repair and rollback.
type serviceImage struct {
	service string
	tag     string
}

// releaseImageName keeps builds isolated even when Compose would give two
// project/service pairs the same tag (shop-qa/east-app and shop-qa-east/app).
func releaseImageName(project, service, build string) string {
	return fmt.Sprintf("forj.local/release:%x", sha256.Sum256([]byte(project+"/"+service+"/"+build)))
}

// imageName preserves the original Compose default for previously saved releases.
func (m releaseManifest) imageName(project, service string) string {
	if image := m.Services[service].Image; image != "" {
		return image
	}
	return project + "-" + service
}

// bindImages derives verification and cleanup data from the saved manifest.
// Keeping it out of the serialized record preserves release IDs and rollback history.
func (r *deploymentRelease) bindImages(stored map[string]artifact, proofs map[string]string) error {
	var manifest releaseManifest
	if err := yaml.Unmarshal([]byte(r.Manifest), &manifest); err != nil {
		return fmt.Errorf("read saved build references: %w", err)
	}
	services := r.runtimeServices()
	names, err := manifest.buildNames(services)
	if err != nil {
		return err
	}
	if _, err := (overrideFiles{}).references(nil, []byte(r.Manifest), true); err != nil {
		return fmt.Errorf("invalid saved Compose input: %w", err)
	}
	for _, name := range names {
		a := stored[name]
		if !validDockerID(a.Binary) || a.Dockerfile == "" {
			return fmt.Errorf("missing saved build reference for %s", name)
		}
	}
	r.imageTags = nil
	for _, name := range services {
		service := manifest.Services[name]
		if !r.overrides[name].image && service.Image == releaseImageName(r.Project, name, service.Build) {
			r.imageTags = append(r.imageTags, service.Image)
		}
		if r.overrides[name].build {
			continue
		}
		if label := stored[strings.TrimPrefix(service.Build, "./")].imageLabel(); label != "" {
			proofs[service.Labels[deploymentBuildLabel]] = label
		}
	}
	r.artifactLabels = proofs
	return nil
}

// retireImages drops private names only after the host has durably stopped
// referencing them. Docker keeps images still in use by a container.
func (h *hostDeployment) retireImages(ctx context.Context, superseded []string) error {
	var stale []string
	for _, tag := range superseded {
		history := h.record.History
		if slices.Contains(history.Active.imageTags, tag) || slices.Contains(history.Previous.imageTags, tag) {
			continue
		}
		if p := h.record.Pending; p != nil && slices.Contains(p.Release.imageTags, tag) {
			continue
		}
		stale = append(stale, tag)
	}
	if len(stale) == 0 {
		return nil
	}
	cmd := compose.Docker(ctx, h.engine.args, append([]string{"image", "rm", "--no-prune"}, stale...)...)
	_, err := cmd.Output()
	if err := dockerChangeResult(ctx, cmd, err, nil); err != nil {
		if recoveryFor(err).unconfirmed {
			return fmt.Errorf("release saved, but removing unused images needs verification: %w", err)
		}
		deploymentProgress.Infof("Release saved. Some unused images for %s may remain on the Docker host.", h.project)
	}
	return nil
}

// imageLabel reads the final instruction written by imageRecipe. Older recipes
// without this marker still need a build before their image can be trusted.
func (a artifact) imageLabel() string {
	_, label, ok := strings.Cut(a.Dockerfile, "\nLABEL "+artifactLabel+"=")
	label = strings.TrimSuffix(label, "\n")
	if !ok || !validDockerID(label) {
		return ""
	}
	return label
}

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

// unreferencedBuilds identifies unused portable directories independently of remote state.
func unreferencedBuilds(files []string) []string {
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
		unused = append(unused, name)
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
	cmd.Env = append(cmd.Environ(), build.DeployBuildEnv+"=1", "PATH="+buildPath, "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0")
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("build %s: %w", name, err)
	}
	return stageDeploymentImage(dir, contextDir, binary, appDockerfile(name))
}

// appDockerfile gives APP_NAME an image default so production settings and
// named App overlays can supply the display name without changing FORJ_APP.
func appDockerfile(name string) string {
	// Keep the chmod layer out of the final image without requiring BuildKit's COPY --chmod.
	return fmt.Sprintf(`FROM %s AS runtime
RUN mkdir -p /data/_data/sqlite /data/storage && chown -R 65532:65532 /data
WORKDIR /data

FROM runtime AS executable
COPY app /app
RUN chmod 0555 /app

FROM runtime
COPY --from=executable /app /app
USER 65532:65532
ENV APP_NAME=%q
ENTRYPOINT ["/app"]
`, compose.AlpineImage, name)
}

// imageRecipe marks the image itself with its immutable inputs. Compose applies
// service labels at container creation, even when a tag points to the wrong build.
func imageRecipe(dockerfile, binaryDigest string) string {
	return fmt.Sprintf("%s\nLABEL %s=%x\n", dockerfile, artifactLabel, sha256.Sum256([]byte(binaryDigest+dockerfile)))
}

// managedImages permits reuse only for private tags with a verifiable build
// identity. Old recipes and operator-owned images keep their build policy.
func (r deploymentRelease) managedImages(manifest releaseManifest, artifacts map[string]artifact) []serviceImage {
	// --no-build applies to every service. A ports or environment override
	// leaves the generated images intact, but even one operator build needs
	// Compose to resolve the complete project.
	if len(r.overrides) != 0 {
		return nil
	}
	var images []serviceImage
	for _, name := range r.runtimeServices() {
		service := manifest.Services[name]
		if service.Image != releaseImageName(r.Project, name, service.Build) || manifest.artifactLabel(name, artifacts) == "" {
			return nil
		}
		images = append(images, serviceImage{service: name, tag: service.Image})
	}
	return images
}

// artifactLabel maps a Compose service to the build inputs saved on the host.
func (m releaseManifest) artifactLabel(service string, artifacts map[string]artifact) string {
	return artifacts[strings.TrimPrefix(m.Services[service].Build, "./")].imageLabel()
}

// unverifiedImages shares the same read-only image check between status,
// activation and rollback. A tag alone cannot prove which build it contains.
func (d composeDeployment) unverifiedImages(ctx context.Context, manifest releaseManifest, artifacts map[string]artifact, images []serviceImage) []serviceImage {
	tags := make([]string, len(images))
	for i, image := range images {
		tags[i] = image.tag
	}
	labels := d.imageLabels(ctx, tags)
	var missing []serviceImage
	for _, image := range images {
		label := manifest.artifactLabel(image.service, artifacts)
		if label == "" || labels[image.tag] != label {
			missing = append(missing, image)
		}
	}
	return missing
}

// repairImages checks local tags before downloading any executable. An
// interrupted deployment or an external retag can leave only one App stale.
func (r deploymentRelease) repairImages(ctx context.Context, d composeDeployment, out io.Writer) error {
	var manifest releaseManifest
	if err := yaml.Unmarshal([]byte(r.Manifest), &manifest); err != nil {
		return fmt.Errorf("read saved image references: %w", err)
	}
	// Operator-owned build contexts travel with the saved Compose override.
	// Their images follow that override's own build and pull policy.
	var services []string
	for _, name := range r.runtimeServices() {
		if !r.overrides[name].build {
			services = append(services, name)
		}
	}
	if len(services) == 0 {
		return nil
	}
	tags, err := d.imageTags(ctx, manifest, services)
	if err != nil {
		return err
	}
	images := make([]serviceImage, len(services))
	for i, service := range services {
		images[i] = serviceImage{service: service, tag: tags[i]}
	}
	return r.repairImageSet(ctx, d, manifest, images, func(cmd *exec.Cmd) error {
		return runComposeChange(ctx, cmd, out)
	})
}

// prepareManagedImages prevents identical builds from replacing healthy
// containers. Builders can publish a new image ID even for identical layers.
// Only generated, privately tagged images are eligible for this shortcut.
func (r deploymentRelease) prepareManagedImages(ctx context.Context, d composeDeployment, verbose bool) ([]serviceImage, error) {
	if r.work == nil {
		return nil, nil
	}
	var manifest releaseManifest
	if err := yaml.Unmarshal([]byte(r.Manifest), &manifest); err != nil {
		return nil, fmt.Errorf("read saved image references: %w", err)
	}
	images := r.managedImages(manifest, r.work.artifacts)
	if len(images) == 0 {
		return nil, nil
	}
	err := r.repairImageSet(ctx, d, manifest, images, func(cmd *exec.Cmd) error {
		return activateDeployment(ctx, cmd, verbose)
	})
	return images, err
}

// repairImageSet rebuilds and rechecks only the unverified tags before Compose
// can start a migration or replace an App. Resolve tag collisions before building.
func (r deploymentRelease) repairImageSet(ctx context.Context, d composeDeployment, manifest releaseManifest, images []serviceImage, run func(*exec.Cmd) error) error {
	expected := make(map[string]string, len(images))
	for _, image := range images {
		label := manifest.artifactLabel(image.service, r.work.artifacts)
		if other, ok := expected[image.tag]; ok && other != label {
			return fmt.Errorf("multiple saved builds use %s. Give each App a separate image in compose.override.yaml and deploy again", image.tag)
		}
		expected[image.tag] = label
	}
	var rebuild, repaired []string
	for _, image := range d.unverifiedImages(ctx, manifest, r.work.artifacts, images) {
		rebuild = append(rebuild, image.service)
		repaired = append(repaired, image.tag)
	}
	if len(rebuild) == 0 {
		return nil
	}
	build, err := d.command(ctx, append([]string{"build"}, rebuild...))
	if err != nil {
		return err
	}
	names, err := manifest.buildNames(rebuild)
	if err != nil {
		return err
	}
	if err := r.work.fetchBuilds(ctx, names); err != nil {
		return err
	}
	if err := run(build); err != nil {
		return fmt.Errorf("rebuild the saved release before starting services: %w", err)
	}
	labels := d.imageLabels(ctx, repaired)
	for i, tag := range repaired {
		if expected[tag] != "" && labels[tag] != expected[tag] {
			return fmt.Errorf("rebuilt image for %s does not match the saved release. Check compose.override.yaml before retrying", rebuild[i])
		}
	}
	return nil
}

// imageTags resolves operator-defined image names with the same inputs as up.
// Generated stacks without an override need no extra Compose process.
func (d composeDeployment) imageTags(ctx context.Context, manifest releaseManifest, services []string) ([]string, error) {
	var config struct {
		Services map[string]struct{ Image string }
	}
	if len(d.Files) > 1 {
		cmd, err := d.command(ctx, []string{"config", "--format", "json"})
		if err != nil {
			return nil, err
		}
		data, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("resolve saved Compose images: %w", err)
		}
		if err := json.Unmarshal(data, &config); err != nil {
			return nil, fmt.Errorf("read saved Compose images: %w", err)
		}
	}
	tags := make([]string, len(services))
	for i, service := range services {
		tag := manifest.imageName(d.Project, service)
		if override := config.Services[service].Image; override != "" {
			tag = override
		}
		if strings.LastIndexByte(tag, ':') <= strings.LastIndexByte(tag, '/') {
			tag += ":latest"
		}
		tags[i] = tag
	}
	return tags, nil
}

// imageLabels matches by tag because a missing image makes Docker exit nonzero
// and omit that row. Keep verified siblings out of the rebuild in that case.
func (d composeDeployment) imageLabels(ctx context.Context, tags []string) map[string]string {
	const format = `{{range .RepoTags}}{{println . (index $.Config.Labels "` + artifactLabel + `")}}{{end}}`
	cmd := d.docker(ctx, append([]string{"image", "inspect", "--format", format, "--"}, tags...)...)
	cmd.Stderr = nil
	data, _ := cmd.Output()
	labels := make(map[string]string)
	for line := range strings.Lines(string(data)) {
		if tag, label, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
			labels[tag] = label
		}
	}
	return labels
}

// stageDeploymentImage identifies a portable context by both the binary and its runtime instructions.
func stageDeploymentImage(dir, contextDir, binary, dockerfile string) (string, error) {
	sum, err := binaryDigest(binary)
	if err != nil {
		return "", err
	}
	if err := os.Rename(binary, filepath.Join(contextDir, "app")); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(contextDir, "Dockerfile"), []byte(imageRecipe(dockerfile, sum)), 0644); err != nil {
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
