package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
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

	"goforj.dev/command"
	"goforj.dev/console"
	"goforj.dev/internal/atomicfile"
	"goforj.dev/internal/compose"
	"goforj.dev/project"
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

// rollbackLabel distinguishes deployments of the same build without exposing production settings.
func (r deploymentRelease) rollbackLabel() string {
	return fmt.Sprintf("dev.goforj.rollback=%x", sha256.Sum256([]byte(r.DeployedAt+"\x00"+r.Manifest)))
}

// rollbackSwitch distinguishes a temporary App carrying traffic from one waiting for retirement.
type rollbackSwitch struct {
	image     string
	candidate string
	promoted  bool
	repair    func(context.Context) error
}

// pendingRollbackRelease recognizes durable recovery authority only for the
// saved predecessor and services belonging to these two recorded releases.
func (s hostRecord) pendingRollbackRelease(services []serviceStatus) bool {
	p := s.Pending
	r := s.History.Previous
	if p == nil || !p.Rollback || p.Release.ID != r.ID || !p.Release.sameTarget(r) ||
		p.Release.Manifest != r.Manifest || p.Release.Binding != r.Binding ||
		settingsDigest(p.Environment, p.Override, p.Files) != r.Inputs {
		return false
	}
	_, state := s.History.Active.identifyRelease(services)
	return state == "missing" || matchesReleases(services, s.History.Active, r)
}

// pendingRollback accepts stopped proof only after the saved release is live on its original port.
func (r deploymentRelease) pendingRollback(ctx context.Context, args []string, upstream, liveID string) (rollbackSwitch, error) {
	if (liveID == "" || liveID != r.ID) && strings.HasPrefix(upstream, webAlias(r.Project)+":") {
		return rollbackSwitch{}, nil
	}
	stack := r.rollbackStack()
	if stack == nil {
		return rollbackSwitch{}, nil
	}
	name, label := stack.handoffIdentity()
	// After the second switch the main service already runs the previous release.
	// Both that build and the labeled temporary App must match before resuming cleanup.
	promoted := liveID != "" && liveID == r.ID && upstream == webAlias(r.Project)+":"+stack.httpPort()
	if !promoted && upstream != name+":"+stack.httpPort() {
		return rollbackSwitch{}, nil
	}
	query := "-q"
	if promoted {
		// Keep proof across stop, host state updates, and client interruptions.
		query = "-aq"
	}
	id, err := proxyDocker(ctx, args, "ps", query, "--no-trunc", "--filter", "name=^/"+name+"$",
		"--filter", "label="+label, "--filter", "label="+r.rollbackLabel())
	if err != nil {
		return rollbackSwitch{}, fmt.Errorf("check the temporary rollback App: %w", err)
	}
	if id == "" {
		return rollbackSwitch{}, nil
	}
	if !validDockerID(id) {
		return rollbackSwitch{}, errors.New("expected one rollback container")
	}
	return rollbackSwitch{candidate: id, promoted: promoted}, nil
}

// verifyRollbackRoute refuses to take over a forward deployment or another release's rollback.
func (r deploymentRelease) verifyRollbackRoute(ctx context.Context, args []string, liveID string) (rollbackSwitch, error) {
	if r.Domain == "" {
		return rollbackSwitch{}, nil
	}
	stack := deploymentStack{Name: r.Project, Domain: r.Domain}
	upstream, err := stack.activeUpstream(ctx, args)
	if err != nil {
		if hasLegacyProxy(ctx, args) {
			return rollbackSwitch{}, nil
		}
		return rollbackSwitch{}, fmt.Errorf("cannot verify the HTTPS route before rollback: %w", err)
	}
	pending, err := r.pendingRollback(ctx, args, upstream, liveID)
	if err != nil || pending.candidate != "" {
		return pending, err
	}
	if !strings.HasPrefix(upstream, webAlias(r.Project)+":") {
		return rollbackSwitch{}, fmt.Errorf("HTTPS for %s is not routed to the main service, run %s to reconcile the route before rollback", r.Domain, r.work.command("deploy"))
	}
	restored, err := r.ingressStack()
	if err != nil {
		return rollbackSwitch{}, err
	}
	if upstream != webAlias(r.Project)+":"+restored.httpPort() {
		pending.repair = func(ctx context.Context) error {
			return restored.restoreRoute(ctx, args, upstream)
		}
	}
	return pending, nil
}

// pendingMigration prevents a rollback from overwriting the only saved
// credentials for a new database whose migration may have changed the schema.
func (s hostRecord) pendingMigration() bool {
	return s.Pending != nil && s.Pending.Release.Migrates
}

// migrationRollbackReason applies to the migration service even if it found no new migrations.
const migrationRollbackReason = "Migrations disable automatic rollback and forj deploy:rollback, even for code-only updates."

// migrationsBlockRollback checks both directions because either release may
// depend on schema changes the other version cannot handle.
func (h deploymentHistory) migrationsBlockRollback() bool {
	return h.Previous.Migrates || h.Active.Migrates
}

// migrationRecovery keeps recovery on the inspected target. A revision verifies
// the checkout, so the operator needs to select compatible source first.
func migrationRecovery(target string) string {
	return migrationRollbackReason + " Check out a revision compatible with the current database schema, then run " + deploymentCommand(target, "deploy") + ` --revision "$(git rev-parse HEAD)"`
}

// rollbackEligibility checks metadata common to inspection and activation.
func (h deploymentHistory) rollbackEligibility(target deploymentTarget) error {
	if h.Active.Project == "" {
		return fmt.Errorf("no completed deployment on the host. Run %s first", deploymentCommand(h.Active.target, "deploy"))
	}
	if h.migrationsBlockRollback() {
		return errors.New(migrationRecovery(h.Active.target))
	}
	if h.Previous.Project == "" {
		return fmt.Errorf("this deployment has only one release. Run %s to inspect it", deploymentCommand(h.Active.target, "deploy:status"))
	}
	if !h.Previous.compatible(h.Active) {
		return errors.New("no compatible previous release for this target and configuration")
	}
	if target.Domain != h.Active.Domain || target.Ingress != h.Active.Ingress || target.Project != h.Active.Project || target.Publish != h.Active.Publish {
		return errors.New("deployment inputs changed since the last successful deployment")
	}
	return nil
}

// checkRollback rechecks the materialized inputs before invoking Compose.
func (h deploymentHistory) checkRollback(target deploymentTarget) error {
	if err := h.rollbackEligibility(target); err != nil {
		return err
	}
	if err := h.Active.checkInputs(); err != nil {
		return err
	}
	if h.Previous.work != nil {
		return nil
	}
	return h.Previous.checkBuildFiles()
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

// rollbackStack excludes custom Compose services from automatic process overlap.
func (r deploymentRelease) rollbackStack() *deploymentStack {
	if r.Domain == "" || r.Migrates {
		return nil
	}
	// Status has no materialized workspace and checks the override in the host record.
	if r.work != nil {
		if _, err := os.Stat(filepath.Join(r.work.directory(), "compose.override.yaml")); !os.IsNotExist(err) {
			return nil
		}
	}
	stack, _ := r.ingressStack()
	return stack
}

// ingressStack recovers the listener from the saved manifest, independent of the current checkout.
func (r deploymentRelease) ingressStack() (*deploymentStack, error) {
	var manifest releaseManifest
	if err := yaml.Unmarshal([]byte(r.Manifest), &manifest); err != nil {
		return nil, fmt.Errorf("read release listener: %w", err)
	}
	port := manifest.Services[project.DefaultAppName].Environment["API_HTTP_PORT"]
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
		return nil, errors.New("HTTPS release lacks a valid App port")
	}
	stack := newDeploymentStack(r.Project)
	stack.work = r.work
	stack.Domain = r.Domain
	for name, service := range manifest.Services {
		stack.Services[name] = map[string]any{"environment": service.Environment}
	}
	return &stack, nil
}

// rollback resumes a verified switch before changing descriptors or building another temporary App.
func (h deploymentHistory) rollback(ctx context.Context, host string, args []string, pending rollbackSwitch, commit func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	stack := h.Previous.rollbackStack()
	if stack != nil {
		owner, err := proxyDocker(ctx, args, "container", "inspect", "--format", `{{index .Config.Labels "dev.goforj.proxy"}}`, proxyContainer)
		if err != nil || (owner != "go-v1" && owner != "nginx-v1") {
			stack = nil
		} else {
			warnNGINX(owner)
			stack.nativeProxy = owner == "go-v1"
		}
	}
	if pending.candidate != "" {
		if stack == nil {
			return fmt.Errorf("cannot verify managed ingress to resume rollback. Leave both containers running and retry %s", h.Previous.work.command("deploy:rollback"))
		}
		stack.rollbackState = &pending
		if err := h.resumeRollback(ctx, host, args, stack); err != nil {
			return err
		}
	} else if err := h.applyRollback(ctx, host, args, stack); err != nil {
		return err
	}

	// Keep the stopped candidate as proof of this switch until history is durable.
	if err := commit(ctx); err != nil {
		return err
	}
	if stack == nil || stack.rollbackState == nil || stack.rollbackState.candidate == "" {
		return nil
	}
	id := stack.rollbackState.candidate
	if err := removeStoppedHandoff(ctx, args, id); err != nil {
		return fmt.Errorf("rollback is complete and recorded. Remove the stopped temporary App with docker rm %s on the saved Docker host. Do not retry forj deploy:rollback: %w", id, err)
	}
	return nil
}

// resumeRollback uses the already verified candidate without rebuilding the restored release.
func (h deploymentHistory) resumeRollback(ctx context.Context, host string, args []string, stack *deploymentStack) error {
	if stack.rollbackState.promoted {
		if err := stack.drainHandoff(ctx, args, webAlias(stack.Name)); err != nil {
			return err
		}
		// An interrupted client can return long after the replacement stopped serving.
		services, err := inspectDeploymentServices(ctx, args, stack.Name, h.Previous.runtimeServices())
		if err != nil {
			return fmt.Errorf("check the restored services before retiring the temporary App: %w", err)
		}
		if err := h.Previous.releaseMismatch(h.Previous.identifyRelease(services)); err != nil {
			return err
		}
		if err := h.Previous.writeDescriptors(); err != nil {
			return err
		}
		if !h.Previous.servicesReady(services) {
			cmd := stack.handoffCommand(ctx, args, nil, "up", "--detach", "--wait", "--no-build", "--no-recreate", "--pull", "never")
			if err := activateDeployment(cmd, false); err != nil {
				return fmt.Errorf("restored services are not ready. Kept the temporary App. Check %s --logs and retry %s: %w", stack.work.command("deploy:status"), stack.handoffRetryCommand(), err)
			}
		}
		return stopHandoff(ctx, args, stack.rollbackState.candidate)
	}
	name, _ := stack.handoffIdentity()
	return stack.replaceBehindHandoff(ctx, args, stack.rollbackState.candidate, name, func() error {
		return h.applyRollback(ctx, host, args, nil)
	})
}

// applyRollback starts a second instance only when the saved App confirms HTTP-only roles.
func (h deploymentHistory) applyRollback(ctx context.Context, host string, args []string, stack *deploymentStack) error {
	if err := h.Previous.writeDescriptors(); err != nil {
		return errors.Join(err, h.Active.writeDescriptors())
	}
	run := h.Previous.work.runOnHost(host, false)
	if stack != nil {
		image := newHandoffTag()
		defer removeHandoffTags(ctx, args, image)
		if stack.checkRollbackApp(ctx, args, image) {
			return h.deploy(ctx, args, stack, h.Previous, false, run)
		}
		deploymentProgress.Infof("Could not confirm an HTTP-only App. Replacing without overlap.")
	}
	err := run(ctx, "deploy")
	return h.recoverActivation(ctx, args, nil, h.Previous, run, err)
}

// RollbackCmd restores the prior compatible release from the selected host.
type RollbackCmd struct {
	JSON          bool
	Target        string
	NoInteraction bool
}

// Define keeps release recovery separate from rebuilding current source.
func (c *RollbackCmd) Define(cmd *command.Command) {
	cmd.Name("deploy:rollback").Summary("Restore the previous compatible deployment on the saved Docker host")
	cmd.Description(`Run forj deploy:status to check whether the previous release is compatible.
Rollback uses the host's saved settings and builds, even from a fresh clone.
Database Apps run migrations on every deploy, even for code-only changes.
For those Apps, check out a revision compatible with the current schema
and run forj deploy --revision "$(git rev-parse HEAD)" instead.
If requests delay an HTTPS switch, leave both containers running and retry.
For unattended recovery, pass --target NAME --no-interaction.`)
	cmd.Flag(&c.JSON).Help("Report the restored release as JSON")
	operationFlagsForTarget(cmd, &c.Target, &c.NoInteraction)
}

// Run verifies the host, current release and compatibility before reactivating a saved build.
func (c *RollbackCmd) Run(ctx context.Context) (runErr error) {
	ctx, h, err := openDeployment(ctx, c.Target)
	if err != nil {
		return err
	}
	if h.record.pendingMigration() {
		return fmt.Errorf("%s The last deployment is unfinished. Check %s and retry %s after correcting the failure", migrationRollbackReason, deploymentCommand(h.name, "deploy:status"), deploymentCommand(h.name, "deploy"))
	}
	if err := checkManagedMounts(h.record.Override); err != nil {
		return err
	}
	if err = h.workingFiles(); err != nil {
		return err
	}
	defer func() { runErr = errors.Join(runErr, h.work.close()) }()
	history := h.record.History
	target := h.pinnedTarget()
	if err := history.checkRollback(target); err != nil {
		return err
	}
	if err := h.approve("deploy:rollback", c.Target, c.NoInteraction, "Restore release "+history.Previous.summary().ID); err != nil {
		return err
	}
	ctx, stop := deploymentSignals(ctx)
	defer stop()
	unlock, err := h.lock(ctx, lockRollback)
	if err != nil {
		return err
	}
	defer func() { runErr = h.unlock(runErr, unlock) }()
	dockerArgs := h.engine.args
	services, err := inspectDeploymentServices(ctx, dockerArgs, target.Project, history.Active.runtimeServices())
	if err != nil {
		return err
	}
	id, state := history.Active.identifyRelease(services)
	pending, err := history.Previous.verifyRollbackRoute(ctx, dockerArgs, id)
	if err != nil {
		return err
	}
	finish := func(ctx context.Context) error {
		if pending.repair != nil {
			if err := pending.repair(ctx); err != nil {
				return fmt.Errorf("restored services but could not verify HTTPS. Check %s and retry %s: %w", deploymentCommand(h.name, "deploy:status"), deploymentCommand(h.name, "deploy:rollback"), err)
			}
		}
		return h.finish(ctx)
	}
	if target.Domain == "" {
		if err := checkPrivateRoute(ctx, dockerArgs, target.Project, h.name); err != nil {
			return err
		}
	}
	durableRollback := h.record.pendingRollbackRelease(services)
	if durableRollback && pending.candidate == "" && id == history.Previous.ID && id != history.Active.ID && history.Previous.servicesReady(services) {
		if err := finish(ctx); err != nil {
			return err
		}
		if c.JSON {
			return json.NewEncoder(os.Stdout).Encode(history.Previous.summary())
		}
		console.Successf("Saved restored release %s for %s without restarting services", history.Previous.summary().ID, target.Project)
		history.Previous.printRestoredAccess(ctx, os.Stdout, h, services)
		return nil
	}
	if err := history.verifyLiveRollback(id, state, pending.candidate != "" || durableRollback, services); err != nil {
		return err
	}
	// A promoted rollback only verifies and retires the existing candidate. Staging
	// a rollback preserves its saved artifacts without uploading local build files.
	if !pending.promoted {
		if err := history.Previous.fetchBuilds(ctx); err != nil {
			return err
		}
	}
	if err := h.stage(ctx, pendingRelease{Release: history.Previous, Rollback: true}); err != nil {
		return err
	}
	deploymentProgress.Actionf("Restoring %s", target.Project)
	if err := history.rollback(ctx, target.Host, dockerArgs, pending, finish); err != nil {
		return err
	}
	if c.JSON {
		return json.NewEncoder(os.Stdout).Encode(history.Previous.summary())
	}
	console.Successf("Restored %s · release %s", target.Project, history.Previous.summary().ID)
	history.Previous.printRestoredAccess(ctx, os.Stdout, h, nil)
	return nil
}
