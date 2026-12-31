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
	"strconv"
	"strings"
	"time"

	"goforj.dev/internal/atomicfile"
	"goforj.dev/internal/compose"
	"gopkg.in/yaml.v3"
)

var errRecoveryIncomplete = errors.New("last healthy release recovery is incomplete")

// deploymentRelease stores generated descriptors only. The host record holds private settings separately.
type deploymentRelease struct {
	work           *releaseWork
	artifactLabels map[string]string // Saved build label to expected image artifact.
	imageTags      []string          // Only private references generated for this release may be retired.
	overrides      map[string]imageOverride
	target         string // Bound at load time so even checks without a workspace can suggest safe commands.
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
	r := deploymentRelease{work: s.work, target: s.work.targetName(), ID: s.releaseID, Generation: s.generation, Daemon: daemon, Project: s.Name, Domain: s.Domain, Ingress: s.Ingress, Publish: s.Listeners.spec()}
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

// compatible limits automatic recovery to replacements with the same schema, topology and operator inputs.
func (r deploymentRelease) compatible(next deploymentRelease) bool {
	return !r.Migrates && r.sameTarget(next)
}

// sameTarget allows reuse of identical deployment inputs without authorizing a schema rollback.
func (r deploymentRelease) sameTarget(next deploymentRelease) bool {
	return r.Daemon != "" && r.Daemon == next.Daemon && r.Project == next.Project && r.Domain == next.Domain && r.Ingress == next.Ingress &&
		r.Publish == next.Publish && r.Migrates == next.Migrates && r.Inputs == next.Inputs && slices.Equal(r.Apps, next.Apps) &&
		strings.HasPrefix(r.Manifest, deploymentHeader) && strings.HasPrefix(r.Binding, deploymentHeader)
}

// releaseRunner keeps promotion and recovery on the same Docker host and portable binding.
type releaseRunner func(ctx context.Context, action string) error

// migrationTarget keeps child migration diagnostics on the controller's selected target.
const migrationTarget = "_FORJ_MIGRATION_TARGET"

// runOnHost binds the destination once, allowing recovery to set its own timeout.
func (w *releaseWork) runOnHost(host string, verbose bool) releaseRunner {
	return func(ctx context.Context, action string) error {
		executable, err := os.Executable()
		if err != nil {
			return err
		}
		cmd := exec.CommandContext(ctx, executable, action)
		cmd.Dir = w.directory()
		cmd.Stdin = os.Stdin
		if host != "" {
			cmd.Env = append(os.Environ(), "DOCKER_CONTEXT=", "DOCKER_HOST=ssh://"+host)
		} else if name := compose.DockerContext(ctx); name != "" {
			cmd.Env = append(os.Environ(), "DOCKER_CONTEXT="+name)
		}
		if w != nil {
			cmd.Env = compose.ReleaseEnvironment(cmd.Environ())
		}
		// The controller already checks and reconciles ports under the Project lock.
		cmd.Env = append(cmd.Environ(), deploymentParent+"="+strconv.Itoa(os.Getpid()), migrationTarget+"="+w.targetName())
		return runBundleController(ctx, cmd, verbose)
	}
}

// runBundleController lets the child stop Compose before recovery starts, even
// when a CI runner sends TERM only to the parent. Bound the wait for a stuck child.
func runBundleController(ctx context.Context, cmd *exec.Cmd, verbose bool) error {
	cmd.Cancel = func() error {
		if err := cmd.Process.Signal(os.Interrupt); err != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
	cmd.WaitDelay = 10 * time.Second
	err := activateDeployment(cmd, verbose)
	if err != nil && ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return err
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
func (r deploymentRelease) restore(ctx context.Context, args []string, images []handoffImage, run releaseRunner) error {
	if err := r.checkInputs(); err != nil {
		return err
	}
	// Recovery holds the host lock. Give both the download and activation a
	// single bounded window, even if the original deployment was canceled.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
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
	err := stack.activateRouted(ctx, args, h.Active, next, verbose, func(images []handoffImage, prepared *exec.Cmd) (activationErr error) {
		action := "deploy"
		var previous []handoffImage
		if len(images) > 0 {
			if h.Active.compatible(next) {
				// Unverified or incomplete live identities use the checked saved-source recovery path.
				previous, _ = h.Active.retainHandoffImages(ctx, args, images)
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
			return activateDeployment(prepared, verbose)
		}
		err := run(ctx, action)
		return h.recoverActivation(ctx, args, previous, next, run, err)
	})
	if err != nil && !started && h.Active.sameTarget(next) {
		return errors.Join(err, h.Active.writeDescriptors())
	}
	return err
}

// recoverActivation returns the original failure even when the last healthy release recovers.
func (h deploymentHistory) recoverActivation(ctx context.Context, args []string, images []handoffImage, next deploymentRelease, run releaseRunner, err error) error {
	if err == nil || !h.Active.compatible(next) {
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
	var manifest releaseManifest
	if err := yaml.Unmarshal([]byte(r.Manifest), &manifest); err != nil {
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
