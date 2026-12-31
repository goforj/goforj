package deploy

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"goforj.dev/internal/atomicfile"
	"goforj.dev/internal/compose"
	"gopkg.in/yaml.v3"
)

// releaseContext holds one command's workspace and the evidence derived from
// the verified Docker host. It never crosses the host record boundary.
type releaseContext struct {
	view           *releaseView
	work           *releaseWork
	artifactLabels map[string]string // Saved build label to expected image artifact.
	imageTags      []string          // Only private references generated for this release may be retired.
	overrides      map[string]imageOverride
	target         string // Bound at load time so even checks without a workspace can suggest safe commands.
}

// deploymentRelease stores the generated descriptors. The host record keeps
// credentials separately, and every command reconstructs its own context.
type deploymentRelease struct {
	releaseContext `json:"-"`
	ID             string `json:",omitempty"`
	Generation     string `json:",omitempty"`
	Publish        string `json:",omitempty"`
	Revision       string `json:",omitempty"`
	DeployedAt     string `json:",omitempty"`
	Daemon         string
	Project        string
	Domain         string
	Ingress        string
	Manifest       string
	Binding        string
	Inputs         string
	Apps           []string
	Migrates       bool
}

// deploymentHistory retains the last distinct release for rollback.
type deploymentHistory struct {
	Active   deploymentRelease
	Previous deploymentRelease
}

// releaseManifest reads the generated service settings without requiring today's Project source.
type releaseManifest struct {
	Services map[string]struct {
		Build       string
		Image       string
		Labels      map[string]string
		Environment map[string]string
	}
}

// releaseView belongs to one verified host read. It is never serialized or
// shared across commands. The original text ties each decoded file to its
// contents even if recovery replaces a descriptor on a copy of the release.
type releaseView struct {
	manifestText string
	bindingText  string
	manifest     releaseManifest
	binding      compose.Binding
}

// bindRelease verifies one saved release without attaching partially checked
// inputs to its history. During a handoff, services from any verified release
// can be running, so they share the same set of expected image labels.
func (s *hostRecord) bindRelease(r deploymentRelease, overrides map[string]imageOverride, proofs map[string]string) (releaseContext, error) {
	bound := releaseContext{target: s.Target, work: r.work, overrides: overrides}
	if r.Project == "" {
		return bound, nil
	}
	if r.Project != s.Project || r.Daemon != s.Daemon || !validDockerID(r.ID) ||
		!strings.HasPrefix(r.Manifest, deploymentHeader) || !strings.HasPrefix(r.Binding, deploymentHeader) {
		return releaseContext{}, fmt.Errorf("invalid saved release for %s", s.Project)
	}
	b, err := r.parsedBinding()
	if err != nil || b.Project != s.Project || b.Host != "" || b.EnvFile != ".env" ||
		!slices.Equal(b.Files, []string{"compose.yaml"}) && !slices.Equal(b.Files, []string{"compose.yaml", "compose.override.yaml"}) {
		return releaseContext{}, fmt.Errorf("invalid saved Compose binding for %s", s.Project)
	}
	if err := (composeDeployment{Binding: b}).validate(); err != nil {
		return releaseContext{}, err
	}
	manifest, err := r.parsedManifest()
	if err != nil {
		return releaseContext{}, fmt.Errorf("read saved build references: %w", err)
	}
	bound.view = &releaseView{manifestText: r.Manifest, bindingText: r.Binding, manifest: manifest, binding: b}
	if err := bound.bindImages(r, s.Artifacts, proofs); err != nil {
		return releaseContext{}, err
	}
	return bound, nil
}

// parsedManifest shares read-only service definitions across status, routing
// and image checks. New releases and portable bundles can arrive without a view.
func (r deploymentRelease) parsedManifest() (releaseManifest, error) {
	if r.view != nil && r.view.manifestText == r.Manifest {
		return r.view.manifest, nil
	}
	var manifest releaseManifest
	err := yaml.Unmarshal([]byte(r.Manifest), &manifest)
	return manifest, err
}

// parsedBinding keeps workspace paths and command-specific edits private to
// the caller. Otherwise a second operation could prefix an already bound path.
func (r deploymentRelease) parsedBinding() (compose.Binding, error) {
	if r.view == nil || r.view.bindingText != r.Binding {
		return compose.ParseBinding([]byte(r.Binding))
	}
	b := r.view.binding
	b.Files = slices.Clone(b.Files)
	b.Migrations = slices.Clone(b.Migrations)
	b.Apps = maps.Clone(b.Apps)
	return b, nil
}

// inputs fingerprints the files that Compose will consume, including the
// snapshot of any auxiliary files from a project-owned override.
func (w *releaseWork) inputs() (string, error) {
	env, err := os.ReadFile(filepath.Join(w.directory(), ".env"))
	if err != nil {
		return "", err
	}
	override, err := optionalInput(filepath.Join(w.directory(), "compose.override.yaml"))
	if err != nil {
		return "", err
	}
	var files overrideFiles
	if w != nil {
		files = w.files
	}
	return settingsDigest(env, override, files), nil
}

// settingsDigest lets status compare the in-memory record without writing
// production secrets to disk. The same ordering applies across all clients.
func settingsDigest(env, override []byte, files overrideFiles) string {
	hash := sha256.New()
	fmt.Fprintf(hash, ".env:%d:", len(env))
	hash.Write(env)
	if override != nil {
		fmt.Fprintf(hash, "compose.override.yaml:%d:", len(override))
		hash.Write(override)
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		file := files[name]
		fmt.Fprintf(hash, "file:%d:%s:%t:%d:", len(name), name, file.Executable, len(file.Data))
		hash.Write(file.Data)
	}
	return fmt.Sprintf("%x", hash.Sum(nil))
}

// checkInputs protects a saved or ready release when another process edits the files Compose will read.
func (r deploymentRelease) checkInputs() error {
	current, err := r.work.inputs()
	if err != nil {
		return fmt.Errorf("cannot read production settings: %w", err)
	}
	if current != r.Inputs {
		return fmt.Errorf("production settings have changed. Check .env and compose.override.yaml, then run %s from the Project root", r.work.command("deploy"))
	}
	return nil
}

// release captures exactly the generated inputs that will be handed to Compose.
func (s deploymentStack) release(daemon string) (deploymentRelease, error) {
	r := deploymentRelease{
		releaseContext: releaseContext{work: s.work, target: s.work.targetName()},
		ID:             s.releaseID, Generation: s.generation, Daemon: daemon, Project: s.Name,
		Domain: s.Domain, Ingress: s.Ingress, Publish: s.Listeners.spec(),
	}
	for name := range s.Apps {
		r.Apps = append(r.Apps, name)
	}
	slices.Sort(r.Apps)
	for name := range s.Services {
		if strings.HasPrefix(name, "migrate_") {
			r.Migrates = true
		}
	}
	for name, field := range map[string]*string{"compose.yaml": &r.Manifest, "forj.deploy.yml": &r.Binding} {
		data, err := os.ReadFile(filepath.Join(s.work.directory(), name))
		if err != nil {
			return r, err
		}
		*field = string(data)
	}
	var err error
	r.Inputs, err = s.work.inputs()
	return r, err
}

// canAutomaticallyRestore limits automatic recovery to replacements with the same schema, topology and operator inputs.
func (r deploymentRelease) canAutomaticallyRestore(next deploymentRelease) bool {
	return !r.Migrates && r.sameDeploymentInputs(next)
}

// sameDeploymentInputs allows reuse of identical deployment inputs without authorizing a schema rollback.
func (r deploymentRelease) sameDeploymentInputs(next deploymentRelease) bool {
	return r.Daemon != "" && r.Daemon == next.Daemon && r.Project == next.Project && r.Domain == next.Domain && r.Ingress == next.Ingress &&
		r.Publish == next.Publish && r.Migrates == next.Migrates && r.Inputs == next.Inputs && slices.Equal(r.Apps, next.Apps) &&
		strings.HasPrefix(r.Manifest, deploymentHeader) && strings.HasPrefix(r.Binding, deploymentHeader)
}

// descriptors limits rollback and retry checks to the generated files that identify this release.
func (r deploymentRelease) descriptors() map[string]string {
	return map[string]string{"compose.yaml": r.Manifest, "forj.deploy.yml": r.Binding}
}

// writeDescriptors restores only generated files, leaving operator credentials and overrides alone.
func (r deploymentRelease) writeDescriptors() error {
	for name, body := range r.descriptors() {
		if err := atomicfile.Write(filepath.Join(r.work.directory(), name), []byte(body), 0644); err != nil {
			return err
		}
	}
	return nil
}

// servicesReady checks each replica after release identity has established the full service set.
func (r deploymentRelease) servicesReady(services []serviceStatus) bool {
	expected := r.runtimeServices()
	for _, service := range services {
		if slices.Contains(expected, service.Service) && (service.State != "running" || service.Health != "" && service.Health != "healthy") {
			return false
		}
	}
	return len(services) > 0
}

// restore prefers retained images and uses saved builds only when recovery must rebuild.
func (r deploymentRelease) restore(ctx context.Context, args []string, images []serviceImage, run releaseRunner) error {
	if err := r.checkInputs(); err != nil {
		return err
	}
	// Recovery holds the host lock. Give both the download and activation a
	// single bounded window, even if the original deployment was canceled.
	ctx, cancel, err := r.recoveryContext(context.WithoutCancel(ctx), args)
	if err != nil {
		return err
	}
	defer cancel()
	// Portable bundles retain their local artifact checks even when original images survived.
	if r.work == nil {
		if err := r.checkBuildFiles(); err != nil {
			return err
		}
	} else if _, err := r.buildNames(); err != nil {
		return err
	}
	if err := r.writeDescriptors(); err != nil {
		return err
	}
	return r.restoreHandoffImages(ctx, args, images, run)
}

// deploy leaves the previous bundle usable when ingress rejects a candidate before Compose starts.
func (h deploymentHistory) deploy(ctx context.Context, args []string, stack *deploymentStack, next deploymentRelease, verbose bool, run releaseRunner) error {
	started := false
	activated := false
	err := stack.activateRouted(ctx, args, h.Active, next, verbose, func(images []serviceImage, prepared *exec.Cmd) (activationErr error) {
		action := "deploy"
		var previous []serviceImage
		if len(images) > 0 {
			if h.Active.canAutomaticallyRestore(next) {
				// Unverified or incomplete live identities use the checked saved-source recovery path.
				var err error
				previous, err = h.Active.retainHandoffImages(ctx, args, images)
				if recoveryFor(err).unconfirmed {
					return err
				}
				defer func() { activationErr = finishHandoffRecovery(ctx, args, previous, activationErr) }()
			}
			// A failed promotion can leave only some Compose tags pointing at the new release.
			if err := next.promoteHandoff(ctx, args, images); err != nil {
				return h.recoverActivation(ctx, args, previous, next, run, err)
			}
			action = "up"
		}
		if stack.reusesRollbackImages() {
			action = "up"
		}
		started = true
		if prepared != nil {
			err := activateDeployment(ctx, prepared, verbose)
			activated = err == nil
			return err
		}
		err := run(ctx, next, action)
		activated = err == nil
		return h.recoverActivation(ctx, args, previous, next, run, err)
	})
	if activated {
		return afterActivation(err)
	}
	if err != nil && !started && h.Active.sameDeploymentInputs(next) {
		return errors.Join(err, h.Active.writeDescriptors())
	}
	return err
}

// recoverActivation returns the original failure even when the last healthy release recovers.
func (h deploymentHistory) recoverActivation(ctx context.Context, args []string, images []serviceImage, next deploymentRelease, run releaseRunner, err error) error {
	if err == nil || recoveryFor(err).unconfirmed || !h.Active.canAutomaticallyRestore(next) {
		return err
	}
	deploymentProgress.Actionf("Restoring the last healthy release of %s", next.Project)
	if recovery := h.Active.restore(ctx, args, images, run); recovery != nil {
		return errors.Join(err, errRecoveryIncomplete, fmt.Errorf("restore last healthy release: %w", recovery))
	}
	return fmt.Errorf("%w\nRestored the last healthy release of %s", err, next.Project)
}

// checkBuildFiles verifies saved artifacts before offering rollback or replacing live descriptors.
func (r deploymentRelease) checkBuildFiles() error {
	// An override can supply its own images and build paths. Compose resolves those at activation.
	if _, err := os.Stat(filepath.Join(r.work.directory(), "compose.override.yaml")); !os.IsNotExist(err) {
		return err
	}
	manifest, err := r.parsedManifest()
	if err != nil {
		return fmt.Errorf("read saved Compose manifest: %w", err)
	}
	for _, app := range r.runtimeServices() {
		build := manifest.Services[app].Build
		if !strings.HasPrefix(build, "./image-") || !filepath.IsLocal(build) {
			continue
		}
		dir := filepath.Join(r.work.directory(), build)
		image, _, err := deploymentImageName(dir, "")
		if err != nil {
			return fmt.Errorf("saved build for %s is incomplete. Restore %s from backup: %w", app, filepath.ToSlash(dir), err)
		}
		if image != filepath.Base(dir) {
			return fmt.Errorf("saved build for %s has changed. Restore %s from backup", app, filepath.ToSlash(dir))
		}
	}
	return nil
}

// runtimeServices includes the transport proxy in startup and artifact checks without making it an App.
func (r deploymentRelease) runtimeServices() []string {
	if r.Publish == "" {
		return r.Apps
	}
	return append(slices.Clone(r.Apps), portProxyService)
}
