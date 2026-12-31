package deploy

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"goforj.dev/project"
	"gopkg.in/yaml.v3"
)

// reusesRollbackImages distinguishes a verified set of retained images from
// a rollback probe that built just the temporary HTTP image.
func (s deploymentStack) reusesRollbackImages() bool {
	return s.rollbackState != nil && len(s.rollbackState.images) > 0
}

// handoffImages isolates partial builds. The migration shares the HTTP image, and rollback
// owns the tag it already inspected. Only newly allocated tags need cleanup here.
func (s deploymentStack) handoffImages(next deploymentRelease) ([]serviceImage, []string) {
	if s.reusesRollbackImages() {
		return s.rollbackState.images, nil
	}
	var images []serviceImage
	var tags []string
	var app string
	if s.rollbackState != nil {
		app = s.rollbackState.image
	} else {
		app = newHandoffTag()
		tags = append(tags, app)
	}
	for _, service := range next.runtimeServices() {
		if service != project.DefaultAppName {
			tag := newHandoffTag()
			images = append(images, serviceImage{service, tag})
			tags = append(tags, tag)
		}
	}
	return append(images, serviceImage{project.DefaultAppName, app}), tags
}

// retainHandoffImages pins verified container image IDs because Compose tags can change independently of the live release.
func (r deploymentRelease) retainHandoffImages(ctx context.Context, args []string, images []serviceImage) ([]serviceImage, error) {
	if !validDockerID(r.ID) {
		return nil, errors.New("previous release has no verified build identity")
	}
	ids, err := proxyDocker(ctx, args, "ps", "-aq", "--no-trunc", "--filter", "label=com.docker.compose.project="+r.Project,
		"--filter", "label=com.docker.compose.oneoff=False")
	if err != nil || ids == "" {
		return nil, errors.Join(err, errors.New("previous release containers are unavailable"))
	}
	const format = `{"image":{{json .Image}},` +
		`"project":{{json (index .Config.Labels "com.docker.compose.project")}},` +
		`"service":{{json (index .Config.Labels "com.docker.compose.service")}},` +
		`"build":{{json (index .Config.Labels "dev.goforj.build")}},` +
		`"artifact":{{json (index .Config.Labels "` + artifactLabel + `")}},` +
		`"state":{{json .State.Status}},` +
		`"oneoff":{{json (index .Config.Labels "com.docker.compose.oneoff")}}}`
	query := append([]string{"inspect", "--type", "container", "--format", format, "--"}, strings.Fields(ids)...)
	raw, err := proxyDocker(ctx, args, query...)
	if err != nil {
		return nil, err
	}
	var services []serviceStatus
	byService := make(map[string]string)
	for line := range strings.Lines(raw) {
		var row struct{ Image, Project, Service, Build, Artifact, State, Oneoff string }
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			return nil, err
		}
		digest, ok := strings.CutPrefix(row.Image, "sha256:")
		if row.Project != r.Project || row.Oneoff != "False" || !ok || !validDockerID(digest) ||
			byService[row.Service] != "" && byService[row.Service] != row.Image {
			return nil, errors.New("previous release container images are inconsistent")
		}
		byService[row.Service] = row.Image
		services = append(services, serviceStatus{Service: row.Service, State: row.State, build: row.Build, artifact: row.Artifact})
	}
	if id, state := r.identifyRelease(services); state != "" || id != r.ID {
		return nil, errors.New("previous release container identities do not match the saved release")
	}
	var previous []serviceImage
	for _, image := range images {
		if byService[image.service] == "" {
			return nil, errors.Join(fmt.Errorf("previous release has no verified image for %s", image.service), removeHandoffImages(ctx, args, previous))
		}
		saved := serviceImage{service: image.service, tag: "forj.local/recovery:" + rand.Text()}
		if _, err := proxyDockerChange(ctx, args, "image", "tag", byService[image.service], saved.tag); err != nil {
			if !deploymentOutcomeUnconfirmed(err) {
				err = errors.Join(err, removeHandoffImages(ctx, args, previous))
			}
			return nil, fmt.Errorf("retain previous image for %s: %w", image.service, err)
		}
		previous = append(previous, saved)
	}
	return previous, nil
}

// restoreHandoffImages prefers verified original images and rebuilds checked saved inputs if image restoration fails.
func (r deploymentRelease) restoreHandoffImages(ctx context.Context, args []string, images []serviceImage, run releaseRunner) error {
	if len(images) == 0 {
		if err := r.fetchBuilds(ctx); err != nil {
			return err
		}
		return run(ctx, r, "deploy")
	}
	err := r.promoteHandoff(ctx, args, images)
	if err == nil {
		err = run(ctx, r, "up")
	}
	if err == nil || deploymentOutcomeUnconfirmed(err) {
		return err
	}
	// Reuse the original recovery deadline and recheck inputs before a fallback build.
	fallback := r.checkInputs()
	if fallback == nil {
		fallback = r.fetchBuilds(ctx)
	}
	if fallback == nil {
		fallback = run(ctx, r, "deploy")
	}
	if fallback != nil {
		return errors.Join(err, fallback)
	}
	return nil
}

// needsHandoffRecovery keeps the replacement serving until a failed recovery
// or an unconfirmed Compose write can be reconciled with the Docker host.
func needsHandoffRecovery(err error) bool {
	return errors.Is(err, errRecoveryIncomplete) || deploymentOutcomeUnconfirmed(err)
}

// finishHandoffRecovery preserves exact image references whenever recovery cannot complete safely.
func finishHandoffRecovery(ctx context.Context, args []string, images []serviceImage, activationErr error) error {
	if needsHandoffRecovery(activationErr) && len(images) > 0 {
		var refs []string
		for _, image := range images {
			refs = append(refs, image.service+"="+image.tag)
		}
		return errors.Join(activationErr, fmt.Errorf("retained previous images on the Docker host: %s", strings.Join(refs, ", ")))
	}
	return errors.Join(activationErr, removeHandoffImages(ctx, args, images))
}

// removeHandoffImages releases retained image references after promotion or recovery finishes.
func removeHandoffImages(ctx context.Context, args []string, images []serviceImage) error {
	var tags []string
	for _, image := range images {
		tags = append(tags, image.tag)
	}
	if len(tags) > 0 {
		return removeHandoffTags(ctx, args, tags...)
	}
	return nil
}

// promoteHandoff makes each checked image available to Compose without another build.
func (r deploymentRelease) promoteHandoff(ctx context.Context, args []string, images []serviceImage) error {
	var manifest releaseManifest
	if err := yaml.Unmarshal([]byte(r.Manifest), &manifest); err != nil {
		return fmt.Errorf("read release image names: %w", err)
	}
	for _, image := range images {
		destination := manifest.imageName(r.Project, image.service)
		if image.tag == destination {
			continue
		}
		if _, err := proxyDockerChange(ctx, args, "image", "tag", image.tag, destination); err != nil {
			return fmt.Errorf("promote image for %s: %w", image.service, err)
		}
	}
	return nil
}

// newHandoffTag separates the candidate from all operator and Compose image names.
func newHandoffTag() string {
	return "forj.local/handoff:" + rand.Text()
}

// removeHandoffTags releases the private names in one Docker call, even after a partial build.
func removeHandoffTags(ctx context.Context, args []string, tags ...string) error {
	clean, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	// The completed migration container may still reference this private tag.
	_, err := proxyDockerChange(clean, args, append([]string{"image", "rm", "--force", "--no-prune"}, tags...)...)
	if deploymentOutcomeUnconfirmed(err) {
		return err
	}
	// A known cleanup failure only leaves a private tag for later pruning.
	return nil
}
