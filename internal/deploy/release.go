package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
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

const releaseHistoryPath = "_data/forj/production-releases.json"

var errRecoveryIncomplete = errors.New("last healthy release recovery is incomplete")

// deploymentRelease stores generated descriptors only. Credentials remain in the operator's environment.
type deploymentRelease struct {
	ID         string `json:",omitempty"`
	Generation string `json:",omitempty"`
	Publish    string `json:",omitempty"`
	Revision   string `json:",omitempty"`
	DeployedAt string `json:",omitempty"`
	Daemon     string
	Project    string
	Domain     string
	Ingress    string
	Manifest   string
	Binding    string
	Inputs     string
	Apps       []string
	Migrates   bool
}

type deploymentHistory struct {
	Active   deploymentRelease
	Previous deploymentRelease
}

// releaseManifest reads the generated service settings without requiring today's Project source.
type releaseManifest struct {
	Services map[string]struct {
		Build       string
		Labels      map[string]string
		Environment map[string]string
	}
}

// readDeploymentHistory rejects corrupt state before attempting a replacement.
func readDeploymentHistory() (deploymentHistory, error) {
	var history deploymentHistory
	data, err := os.ReadFile(releaseHistoryPath)
	if os.IsNotExist(err) {
		return history, nil
	}
	if err != nil {
		return history, err
	}
	if err := json.Unmarshal(data, &history); err != nil {
		return history, fmt.Errorf("read %s: %w", releaseHistoryPath, err)
	}
	return history, nil
}

// record preserves the previous distinct release across no-change deploys.
func (h deploymentHistory) record(next deploymentRelease) error {
	if h.Active.Manifest != next.Manifest || h.Active.Inputs != next.Inputs || h.Active.Daemon != next.Daemon {
		h.Previous = h.Active
	}
	next.DeployedAt = time.Now().UTC().Format(time.RFC3339)
	h.Active = next
	data, err := json.Marshal(h)
	if err != nil {
		return err
	}
	return atomicfile.Write(releaseHistoryPath, data, 0600)
}

// releaseInputs detects manual changes without saving copies of credentials or overrides.
func releaseInputs() (string, error) {
	hash := sha256.New()
	for _, name := range []string{".env", "compose.override.yaml"} {
		data, err := os.ReadFile(filepath.Join(deploymentDir, name))
		if name == "compose.override.yaml" && os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		fmt.Fprintf(hash, "%s:%d:", name, len(data))
		hash.Write(data)
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

// checkInputs protects a saved or ready release when another process edits the files Compose will read.
func (r deploymentRelease) checkInputs() error {
	current, err := releaseInputs()
	if err != nil {
		return fmt.Errorf("cannot read production settings: %w", err)
	}
	if current != r.Inputs {
		return errors.New("production settings have changed. Review deploy/production/.env and compose.override.yaml, then run forj deploy from the Project root")
	}
	return nil
}

// release captures exactly the generated inputs that will be handed to Compose.
func (s deploymentStack) release(daemon string) (deploymentRelease, error) {
	r := deploymentRelease{ID: s.releaseID, Generation: s.generation, Daemon: daemon, Project: s.Name, Domain: s.Domain, Ingress: s.Ingress, Publish: s.Listeners.spec()}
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
		data, err := os.ReadFile(filepath.Join(deploymentDir, name))
		if err != nil {
			return r, err
		}
		*field = string(data)
	}
	var err error
	r.Inputs, err = releaseInputs()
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

// runOnHost binds the destination once, allowing recovery to set its own timeout.
func runOnHost(host string, verbose bool) releaseRunner {
	return func(ctx context.Context, action string) error {
		executable, err := os.Executable()
		if err != nil {
			return err
		}
		cmd := exec.CommandContext(ctx, executable, action)
		cmd.Dir = deploymentDir
		cmd.Stdin = os.Stdin
		if host != "" {
			cmd.Env = append(os.Environ(), "DOCKER_CONTEXT=", "DOCKER_HOST=ssh://"+host)
		} else if name := compose.DockerContext(ctx); name != "" {
			cmd.Env = append(os.Environ(), "DOCKER_CONTEXT="+name)
		}
		// The controller already checks and reconciles ports under the Project lock.
		cmd.Env = append(cmd.Environ(), deploymentParent+"="+strconv.Itoa(os.Getpid()))
		return activateDeployment(cmd, verbose)
	}
}

// routedManifest keeps an offline render for another machine from replacing a recorded release.
// The controller can reuse a recorded release without rewriting the portable files on disk.
func (r deploymentRelease) routedManifest(domain string) (string, error) {
	// Unroute disconnects HTTPS without changing the last deployed manifest or its transport ports.
	if (domain != "" && domain != r.Domain) || !strings.HasPrefix(r.Manifest, deploymentHeader) {
		return "", errors.New("the saved release does not match the managed route. Run forj deploy from the Project root")
	}
	current, err := os.ReadFile(filepath.Join(deploymentDir, "compose.yaml"))
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	unchanged := string(current) == r.Manifest
	if !unchanged || r.Inputs != "" {
		if err := r.checkInputs(); err != nil {
			return "", err
		}
	}
	// Even an unchanged manifest can rebuild a missing image from a modified directory.
	if err := r.checkBuildFiles(); err != nil {
		return "", err
	}
	if unchanged {
		return "", nil
	}
	return r.Manifest, nil
}

// descriptors limits rollback and retry checks to the generated files that identify this release.
func (r deploymentRelease) descriptors() map[string]string {
	return map[string]string{"compose.yaml": r.Manifest, "forj.deploy.yml": r.Binding}
}

// writeDescriptors restores only generated files, leaving operator credentials and overrides alone.
func (r deploymentRelease) writeDescriptors() error {
	for name, body := range r.descriptors() {
		if err := atomicfile.Write(filepath.Join(deploymentDir, name), []byte(body), 0644); err != nil {
			return err
		}
	}
	return nil
}

// restoredLocally recognizes a completed replacement whose final history write failed.
// A previous build on the host alone cannot distinguish a retry from a stale checkout.
func (h deploymentHistory) restoredLocally(liveID string, services []serviceStatus) bool {
	if liveID != h.Previous.ID || liveID == h.Active.ID || !validDockerID(liveID) || !validDockerID(h.Active.ID) ||
		h.Active.Manifest == h.Previous.Manifest || !h.Previous.servicesReady(services) {
		return false
	}
	for name, want := range h.Previous.descriptors() {
		got, err := os.ReadFile(filepath.Join(deploymentDir, name))
		if err != nil || string(got) != want {
			return false
		}
	}
	return true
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

// restore uses the saved build contexts so a broken checkout cannot prevent recovery.
func (r deploymentRelease) restore(ctx context.Context, run releaseRunner) error {
	if err := r.checkInputs(); err != nil {
		return err
	}
	if err := r.checkBuildFiles(); err != nil {
		return err
	}
	if err := r.writeDescriptors(); err != nil {
		return err
	}
	// Closing the original request must not leave rejected tags under the saved release.
	// The caller still holds the deployment lock until this bounded repair finishes.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
	defer cancel()
	// The runner rebuilds saved inputs unless activation retained the original images for recovery.
	return run(ctx, "deploy")
}

// deploy leaves the previous bundle usable when ingress rejects a candidate before Compose starts.
func (h deploymentHistory) deploy(ctx context.Context, args []string, stack *deploymentStack, next deploymentRelease, verbose bool, run releaseRunner) error {
	started := false
	err := stack.activateRouted(ctx, args, h.Active, next, verbose, func(images []handoffImage, prepared *exec.Cmd) (activationErr error) {
		action := "deploy"
		recoverRun := run
		if len(images) > 0 {
			if h.Active.compatible(next) {
				// Unverified or incomplete live identities use the checked saved-source recovery path.
				previous, _ := h.Active.retainHandoffImages(ctx, args, images)
				defer func() { activationErr = finishHandoffRecovery(ctx, args, previous, activationErr) }()
				recoverRun = func(ctx context.Context, _ string) error {
					return h.Active.restoreHandoffImages(ctx, args, previous, run)
				}
			}
			// A failed promotion can leave only some Compose tags pointing at the new release.
			if err := stack.promoteHandoff(ctx, args, images); err != nil {
				return h.recoverActivation(ctx, next, recoverRun, err)
			}
			action = "up"
		}
		started = true
		if prepared != nil {
			return activateDeployment(prepared, verbose)
		}
		err := run(ctx, action)
		return h.recoverActivation(ctx, next, recoverRun, err)
	})
	if err != nil && !started && h.Active.sameTarget(next) {
		return errors.Join(err, h.Active.writeDescriptors())
	}
	return err
}

// recoverActivation returns the original failure even when the last healthy release recovers.
func (h deploymentHistory) recoverActivation(ctx context.Context, next deploymentRelease, run releaseRunner, err error) error {
	if err == nil || !h.Active.compatible(next) {
		return err
	}
	deploymentProgress.Actionf("Restoring the last healthy release of %s", next.Project)
	if recovery := h.Active.restore(ctx, run); recovery != nil {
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
}

// pendingRollback accepts stopped proof only after the saved release is live on its original port.
func (r deploymentRelease) pendingRollback(ctx context.Context, args []string, upstream, liveID string) (rollbackSwitch, error) {
	stack := r.rollbackStack()
	if stack == nil {
		return rollbackSwitch{}, nil
	}
	name, label := stack.handoffIdentity()
	// After the second switch the main service already runs the previous release.
	// Both that build and the labeled temporary App must match before resuming cleanup.
	promoted := liveID != "" && liveID == r.ID && upstream == r.Project+"-web:"+stack.httpPort()
	if !promoted && upstream != name+":"+stack.httpPort() {
		return rollbackSwitch{}, nil
	}
	query := "-q"
	if promoted {
		// Keep proof across stop, local history writes, and client interruptions.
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
	if err != nil || pending.candidate != "" || strings.HasPrefix(upstream, r.Project+"-web:") {
		return pending, err
	}
	return rollbackSwitch{}, fmt.Errorf("HTTPS for %s is not routed to the main service, run forj deploy to reconcile the route before rollback", r.Domain)
}

// checkRollback keeps the status hint and rollback command on the same local eligibility checks.
func (h deploymentHistory) checkRollback(target deploymentTarget) error {
	if h.Active.Project == "" {
		return errors.New("no deployment in this checkout. Run forj deploy first")
	}
	if h.Previous.Project == "" {
		return errors.New("this checkout has only one release. Run forj deploy:status to inspect it")
	}
	if h.Previous.Migrates || h.Active.Migrates {
		return errors.New("automatic rollback is disabled for releases with migrations")
	}
	if !h.Previous.compatible(h.Active) {
		return errors.New("no compatible previous release for this target and configuration")
	}
	if err := h.Active.checkInputs(); err != nil {
		return err
	}
	if target.Domain != h.Active.Domain || target.Ingress != h.Active.Ingress || target.Project != h.Active.Project || target.Publish != h.Active.Publish {
		return errors.New("deployment inputs changed since the last successful deployment")
	}
	return h.Previous.checkBuildFiles()
}

// checkBuildFiles verifies saved artifacts before offering rollback or replacing live descriptors.
func (r deploymentRelease) checkBuildFiles() error {
	// An override can supply its own images and build paths. Compose resolves those at activation.
	if _, err := os.Stat(filepath.Join(deploymentDir, "compose.override.yaml")); !os.IsNotExist(err) {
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
		dir := filepath.Join(deploymentDir, build)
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

// rollbackStack recovers the original port and service count from a managed HTTP release.
func (r deploymentRelease) rollbackStack() *deploymentStack {
	if r.Domain == "" || r.Migrates || len(r.Project+"-handoff") > 128 {
		return nil
	}
	if _, err := os.Stat(filepath.Join(deploymentDir, "compose.override.yaml")); !os.IsNotExist(err) {
		return nil
	}
	var manifest releaseManifest
	if yaml.Unmarshal([]byte(r.Manifest), &manifest) != nil {
		return nil
	}
	port := manifest.Services[project.DefaultAppName].Environment["API_HTTP_PORT"]
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
		return nil
	}
	stack := newDeploymentStack(r.Project)
	stack.Domain = r.Domain
	for name, service := range manifest.Services {
		stack.Services[name] = map[string]any{"environment": service.Environment}
	}
	return &stack
}

// rollback resumes a verified switch before changing descriptors or building another temporary App.
func (h deploymentHistory) rollback(ctx context.Context, host string, args []string, pending rollbackSwitch) error {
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
			return errors.New("cannot verify managed ingress to resume rollback. Leave both containers running and retry forj deploy:rollback")
		}
		stack.rollbackState = &pending
		if err := h.resumeRollback(ctx, host, args, stack); err != nil {
			return err
		}
	} else if err := h.applyRollback(ctx, host, args, stack); err != nil {
		return err
	}

	// Keep the stopped candidate as proof of this switch until history is durable.
	if err := h.recordRollback(); err != nil {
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

// recordRollback distinguishes a local bookkeeping failure from a failed service replacement.
func (h deploymentHistory) recordRollback() error {
	if err := h.record(h.Previous); err != nil {
		return fmt.Errorf("the previous release is running, but this checkout could not save its history. Fix write access to %s and retry forj deploy:rollback: %w", releaseHistoryPath, err)
	}
	return nil
}

// resumeRollback uses the already verified candidate without rebuilding the restored release.
func (h deploymentHistory) resumeRollback(ctx context.Context, host string, args []string, stack *deploymentStack) error {
	if stack.rollbackState.promoted {
		if err := stack.drainHandoff(ctx, args, stack.Name+"-web"); err != nil {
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
				return fmt.Errorf("restored services are not ready. Kept the temporary App. Check forj deploy:status --logs and retry forj deploy:rollback: %w", err)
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
	run := runOnHost(host, false)
	if stack != nil {
		image := newHandoffTag()
		defer removeHandoffTags(ctx, args, image)
		if stack.checkRollbackApp(ctx, args, image) {
			return h.deploy(ctx, args, stack, h.Previous, false, run)
		}
		deploymentProgress.Infof("Could not confirm an HTTP-only App. Replacing without overlap.")
	}
	err := run(ctx, "deploy")
	return h.recoverActivation(ctx, h.Previous, run, err)
}

// RollbackCmd reactivates the prior compatible release from the current checkout.
type RollbackCmd struct{}

// Define keeps release recovery separate from rebuilding current source.
func (c *RollbackCmd) Define(cmd *command.Command) {
	cmd.Name("deploy:rollback").Summary("Restore the previous compatible deployment on the saved Docker host")
	cmd.Description(`Run forj deploy:status in the checkout that deployed the Project.
Keep the generated image directories and production settings unchanged.
Rollback restores App code from the saved build, even if the checkout no longer
compiles. Releases with migrations require a separate recovery plan.
If active requests delay the HTTPS switch, leave both containers running
and retry forj deploy:rollback after the requests finish.
If the previous release is running but saving history failed, fix the write
error and retry from the same checkout.

Rollback prints the current HTTP address when available. Use forj deploy:status
to check service health and release history.`)
}

// Run checks daemon identity before changing the local binding or starting services.
func (c *RollbackCmd) Run(ctx context.Context) (runErr error) {
	unlock, err := lockDeployment()
	if err != nil {
		return err
	}
	defer unlock()
	history, err := readDeploymentHistory()
	if err != nil {
		return err
	}
	target, err := deploymentDestination()
	if err != nil {
		return err
	}
	if err := history.checkRollback(target); err != nil {
		return err
	}
	ctx, err = pinDockerContext(ctx, target.Host)
	if err != nil {
		return err
	}
	dockerArgs, err := target.verifiedDocker(ctx, history.Active)
	if err != nil {
		return err
	}
	releaseLock, err := lockDeploymentHost(ctx, dockerArgs, target.Project)
	if err != nil {
		return err
	}
	defer func() { runErr = errors.Join(runErr, releaseLock()) }()
	services, err := inspectDeploymentServices(ctx, dockerArgs, target.Project, history.Active.runtimeServices())
	if err != nil {
		return err
	}
	id, state := history.Active.identifyRelease(services)
	pending, err := history.Previous.verifyRollbackRoute(ctx, dockerArgs, id)
	if err != nil {
		return err
	}
	if target.Domain == "" {
		if err := checkPrivateRoute(ctx, dockerArgs, target.Project); err != nil {
			return err
		}
	}
	if pending.candidate == "" && history.restoredLocally(id, services) {
		if err := history.recordRollback(); err != nil {
			return err
		}
		console.Successf("Saved restored release %s for %s without restarting services", history.Previous.summary().ID, target.Project)
		history.Previous.printRestoredAccess(ctx, os.Stdout, dockerArgs, target.Host, services)
		return nil
	}
	if err := history.verifyLiveRollback(id, state, pending.candidate != "", services); err != nil {
		return err
	}
	console.Actionf("Restoring %s", target.Project)
	if err := history.rollback(ctx, target.Host, dockerArgs, pending); err != nil {
		return err
	}
	console.Successf("Restored %s · release %s", target.Project, history.Previous.summary().ID)
	history.Previous.printRestoredAccess(ctx, os.Stdout, dockerArgs, target.Host, nil)
	return nil
}
