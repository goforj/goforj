package deploy

import (
	"context"
	"errors"

	"goforj.dev/internal/compose"
	"goforj.dev/internal/deploy/hoststate"
	"gopkg.in/yaml.v3"
)

// checkArtifacts checks the normal recovery path in one remote call. An
// incomplete blob store can still support rollback through retained images.
func (h *hostDeployment) checkArtifacts(ctx context.Context, r deploymentRelease) error {
	names, err := r.buildNames()
	if err != nil {
		return err
	}
	if err := h.checkBlobs(ctx, names); err != nil {
		return h.checkRetainedArtifacts(ctx, r, err)
	}
	return nil
}

// checkRetainedArtifacts accepts verified host images when recovery blobs are unavailable.
// An override or legacy recipe retains the rollback path's original rebuild policy.
func (h *hostDeployment) checkRetainedArtifacts(ctx context.Context, r deploymentRelease, blobErr error) error {
	if h.record.Override != nil || ctx.Err() != nil || errors.Is(blobErr, hoststate.ErrCleanupUnconfirmed) {
		return blobErr
	}
	var manifest releaseManifest
	if err := yaml.Unmarshal([]byte(r.Manifest), &manifest); err != nil {
		return blobErr
	}
	images := r.managedImages(manifest, h.record.Artifacts)
	if len(images) == 0 {
		return blobErr
	}
	d := composeDeployment{Binding: compose.Binding{Host: h.shared.Host}}
	unverified := d.unverifiedImages(ctx, manifest, h.record.Artifacts, images)
	if ctx.Err() != nil || len(unverified) == len(images) {
		return blobErr
	}
	if len(unverified) == 0 {
		return nil
	}
	services := make([]string, len(unverified))
	for i, image := range unverified {
		services[i] = image.service
	}
	names, err := manifest.buildNames(services)
	if err != nil {
		return err
	}
	return h.checkBlobs(ctx, names)
}

// checkBlobs verifies remote availability without transferring the binaries.
func (h *hostDeployment) checkBlobs(ctx context.Context, names []string) error {
	digests := make([]string, len(names))
	for i, name := range names {
		digests[i] = h.record.Artifacts[name].Binary
	}
	return h.store.Check(ctx, digests)
}
