package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"goforj.dev/command"
	"goforj.dev/console"
	"goforj.dev/internal/compose"
	"goforj.dev/project"
	"gopkg.in/yaml.v3"
)

// rollbackLabel distinguishes deployments of the same build without exposing production settings.
func (r deploymentRelease) rollbackLabel() string {
	return fmt.Sprintf("dev.goforj.rollback=%x", sha256.Sum256([]byte(r.DeployedAt+"\x00"+r.Manifest)))
}

// rollbackSwitch distinguishes a temporary App carrying traffic from one waiting for retirement.
type rollbackSwitch struct {
	image     string
	images    []handoffImage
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
	images, err := h.Previous.prepareRollbackImages(ctx, host)
	if err != nil {
		return errors.Join(err, h.Active.writeDescriptors())
	}
	if stack != nil {
		var image string
		if len(images) == 0 {
			image = newHandoffTag()
			defer removeHandoffTags(ctx, args, image)
		} else {
			for _, saved := range images {
				if saved.service == project.DefaultAppName {
					image = saved.tag
					break
				}
			}
		}
		if image != "" && stack.checkRollbackApp(ctx, args, image, images) {
			return h.deploy(ctx, args, stack, h.Previous, false, run)
		}
		deploymentProgress.Warnf("%s", handoffWarning("the saved App could not confirm HTTP-only roles"))
	}
	action := "deploy"
	if len(images) > 0 {
		action = "up"
	}
	err = run(ctx, action)
	return h.recoverActivation(ctx, args, nil, h.Previous, run, err)
}

// prepareRollbackImages repairs only missing managed images before changing live services.
// Operator overrides and older image recipes keep their original rebuild policy.
func (r deploymentRelease) prepareRollbackImages(ctx context.Context, host string) ([]handoffImage, error) {
	if r.work == nil {
		return nil, r.fetchBuilds(ctx)
	}
	override, err := optionalInput(filepath.Join(r.work.directory(), "compose.override.yaml"))
	if err != nil {
		return nil, err
	}
	if override != nil {
		return nil, r.fetchBuilds(ctx)
	}
	var manifest releaseManifest
	if err := yaml.Unmarshal([]byte(r.Manifest), &manifest); err != nil {
		return nil, fmt.Errorf("read saved image references: %w", err)
	}
	var images []handoffImage
	for _, name := range r.runtimeServices() {
		service := manifest.Services[name]
		saved := r.work.artifacts[strings.TrimPrefix(service.Build, "./")]
		if service.Image != releaseImageName(r.Project, name, service.Build) || saved.imageLabel() == "" {
			return nil, r.fetchBuilds(ctx)
		}
		images = append(images, handoffImage{service: name, tag: service.Image})
	}
	binding, err := compose.ParseBinding([]byte(r.Binding))
	if err != nil {
		return nil, err
	}
	binding.Host = host
	d := composeDeployment{Binding: binding, generated: true}
	d.bindWorkspace(r)
	if err := r.repairManifestImages(ctx, d, manifest, io.Discard); err != nil {
		return nil, err
	}
	return images, nil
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
	// Staging a rollback preserves saved artifacts without downloading build files.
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
