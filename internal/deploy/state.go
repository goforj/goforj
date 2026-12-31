package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"goforj.dev/internal/compose"
	"goforj.dev/internal/deploy/hoststate"
)

// hostRecord is the single commit point for a Project on one Docker daemon.
// Pending keeps a verified build and its settings recoverable across disconnects.
type hostRecord struct {
	Version        int
	Target         string
	Module         string
	Project        string
	Daemon         string
	History        deploymentHistory
	Environment    []byte
	Override       []byte
	Files          overrideFiles `json:",omitempty"`
	Artifacts      map[string]artifact
	Withdrawn      bool
	PortsWithdrawn bool `json:",omitempty"`
	Pending        *pendingRelease
}

// pendingRelease distinguishes a new deployment from a retry of a rollback.
type pendingRelease struct {
	Release       deploymentRelease
	Environment   []byte
	Override      []byte
	Files         overrideFiles `json:",omitempty"`
	Rollback      bool
	WithdrawPorts bool `json:",omitempty"`
}

// hostDeployment binds the request to the same host for inspection, writing
// and rollback. The hash detects changes made while building or confirming.
type hostDeployment struct {
	destination
	engine   deploymentEngine
	store    hoststate.Store
	record   hostRecord
	snapshot [32]byte
	work     *releaseWork
}

// openDeployment verifies a named target without touching the source build tree.
func openDeployment(ctx context.Context, name string) (context.Context, *hostDeployment, error) {
	d, err := resolveDestination(name, existingTarget)
	if err != nil {
		return ctx, nil, err
	}
	return d.open(ctx)
}

// open carries one configuration snapshot through transport selection and verification.
func (d destination) open(ctx context.Context) (context.Context, *hostDeployment, error) {
	ctx, err := d.transport(ctx)
	if err != nil {
		return ctx, nil, err
	}
	engine, err := d.inspect(ctx)
	if err != nil {
		return ctx, nil, err
	}
	h, err := loadHost(ctx, d, engine)
	if err != nil {
		return ctx, nil, err
	}
	if !h.record.hasRelease() {
		return ctx, nil, fmt.Errorf("no deployment for %s on %s. Run forj deploy --target %s first", d.project, d.label(), d.name)
	}
	return ctx, h, nil
}

// loadHost rejects a copied, corrupt or incompatible record before trusting any
// release paths, Docker options or credentials from it.
func loadHost(ctx context.Context, d destination, engine deploymentEngine) (*hostDeployment, error) {
	h := &hostDeployment{destination: d, engine: engine, store: hoststate.Store{Project: d.project, Args: engine.args}}
	data, err := h.store.Load(ctx)
	if err != nil {
		return nil, fmt.Errorf("read deployment state for %s on %s: %w", d.project, d.label(), err)
	}
	h.snapshot = sha256.Sum256(data)
	if data == nil {
		h.record = hostRecord{Version: 1, Project: d.project, Target: d.name, Module: d.module, Daemon: engine.id, Artifacts: make(map[string]artifact)}
		return h, nil
	}
	if err := json.Unmarshal(data, &h.record); err != nil {
		return nil, fmt.Errorf("invalid deployment state for %s. Restore its host volume from backup", d.project)
	}
	if err := h.record.validate(d, engine.id); err != nil {
		return nil, err
	}
	h.record.History.Active.target = d.name
	h.record.History.Previous.target = d.name
	return h, nil
}

// hasRelease counts an interrupted first deployment as existing host state.
func (s hostRecord) hasRelease() bool {
	return s.History.Active.Project != "" || s.Pending != nil
}

// validate checks host ownership and the fixed set of files understood by the
// CLI. A registry entry can never redirect a command to a different daemon.
func (s *hostRecord) validate(d destination, daemon string) error {
	project := d.project
	if s.Version != 1 || s.Project != project || s.Daemon == "" || s.Daemon != daemon || s.Artifacts == nil {
		return fmt.Errorf("deployment state does not match this Docker daemon and project %s, or requires a different CLI version", project)
	}
	if s.Target != d.name || s.Module != d.module {
		return fmt.Errorf("the deployment named %s already belongs to a different target or Go module. Check deploy.yaml and .goforj.yml", project)
	}
	if !s.hasRelease() {
		return errors.New("deployment state has no active or pending release")
	}
	if s.PortsWithdrawn && s.History.Active.Publish != "" {
		return errors.New("the active release still publishes withdrawn ports")
	}
	overrides, err := s.Files.references(nil, s.Override, false)
	if err != nil {
		return fmt.Errorf("invalid saved Compose override: %w", err)
	}
	s.History.Active.overrides = overrides
	s.History.Previous.overrides = overrides
	releases := []*deploymentRelease{&s.History.Active, &s.History.Previous}
	if s.Pending != nil {
		if s.Pending.WithdrawPorts && (s.Pending.Rollback || s.Pending.Release.Publish != "") {
			return errors.New("invalid request to withdraw ports from a pending release")
		}
		if s.Pending.Release.Project == "" || len(s.Pending.Environment) == 0 {
			return errors.New("invalid pending release on Docker host")
		}
		s.Pending.Release.overrides, err = s.Pending.Files.references(nil, s.Pending.Override, false)
		if err != nil {
			return fmt.Errorf("invalid pending Compose override: %w", err)
		}
		releases = append(releases, &s.Pending.Release)
	}
	if s.History.Active.Project != "" && len(s.Environment) == 0 {
		return errors.New("missing production settings on the deployment host")
	}
	// A partially switched host can have services from any saved release.
	proofs := make(map[string]string)
	for _, r := range releases {
		if r.Project == "" {
			continue
		}
		if r.Project != project || r.Daemon != daemon || !validDockerID(r.ID) || !strings.HasPrefix(r.Manifest, deploymentHeader) || !strings.HasPrefix(r.Binding, deploymentHeader) {
			return fmt.Errorf("invalid saved release for %s", project)
		}
		b, err := compose.ParseBinding([]byte(r.Binding))
		if err != nil || b.Project != project || b.Host != "" || b.EnvFile != ".env" || !slices.Equal(b.Files, []string{"compose.yaml"}) && !slices.Equal(b.Files, []string{"compose.yaml", "compose.override.yaml"}) {
			return fmt.Errorf("invalid saved Compose binding for %s", project)
		}
		if err := (composeDeployment{Binding: b}).validate(); err != nil {
			return err
		}
		manifest, err := r.parsedManifest()
		if err != nil {
			return fmt.Errorf("read saved build references: %w", err)
		}
		if err := r.bindImages(manifest, s.Artifacts, proofs); err != nil {
			return err
		}
		r.view = &releaseView{manifestText: r.Manifest, bindingText: r.Binding, manifest: manifest, binding: b}
	}
	return nil
}

// workingFiles restores only the small Compose inputs for an operation. The
// caller owns cleanup. Inspection and status can use the in-memory record.
func (h *hostDeployment) workingFiles() error {
	return h.prepareWork(h.record.Environment, h.record.Override, h.record.Files)
}

// prepareWork keeps the active release intact while preparing a candidate in
// a fresh directory. Removed override files cannot survive by accident.
func (h *hostDeployment) prepareWork(env, override []byte, files overrideFiles) error {
	w, err := newReleaseWork(h.store)
	if err != nil {
		return err
	}
	h.work = w
	w.target = h.name
	w.artifacts = h.record.Artifacts
	h.record.History.Active.work = w
	h.record.History.Previous.work = w
	w.files = files
	if err := files.restoreInputs(w.dir, override); err != nil {
		return errors.Join(err, w.close())
	}
	if err := w.settings(env, override); err != nil {
		return errors.Join(err, w.close())
	}
	if h.record.History.Active.Project != "" {
		if err := h.record.History.Active.writeDescriptors(); err != nil {
			return errors.Join(err, w.close())
		}
	}
	return nil
}

// lock repeats destination verification under the existing per-Project lock.
// Another checkout can finish a deployment while this client is compiling.
func (h *hostDeployment) lock(ctx context.Context, operation lockOperation) (func() error, error) {
	if _, err := (deploymentTarget{Project: h.project, Host: h.shared.Host}).verifiedDocker(ctx, deploymentRelease{Project: h.project, Daemon: h.engine.id}); err != nil {
		return nil, err
	}
	unlock, err := lockDeploymentHost(ctx, h.engine.args, h.project, operation)
	if err != nil {
		return nil, err
	}
	if err := h.checkLockedState(ctx); err != nil {
		return nil, errors.Join(err, unlock())
	}
	return unlock, nil
}

// checkLockedState protects migrations started by either the active or staged
// release, even when the next checkout drops or renames their services.
func (h *hostDeployment) checkLockedState(ctx context.Context) error {
	raw, err := h.store.Load(ctx)
	if err != nil {
		return err
	}
	if sha256.Sum256(raw) != h.snapshot {
		return fmt.Errorf("another operator changed this deployment. Review %s and retry", deploymentCommand(h.name, "deploy:status"))
	}
	type savedRelease struct {
		name    string
		release deploymentRelease
	}
	releases := []savedRelease{{name: "active", release: h.record.History.Active}}
	if pending := h.record.Pending; pending != nil {
		releases = append(releases, savedRelease{name: "pending", release: pending.Release})
	}
	binding := compose.Binding{Project: h.project}
	for _, saved := range releases {
		if !saved.release.Migrates {
			continue
		}
		b, err := saved.release.parsedBinding()
		if err != nil {
			return fmt.Errorf("read %s migration services: %w", saved.name, err)
		}
		binding.Migrations = append(binding.Migrations, b.Migrations...)
	}
	if len(binding.Migrations) == 0 {
		return nil
	}
	_, err = inspectForMutation(ctx, h.engine.args, binding)
	return err
}

// save publishes a complete record and keeps only artifacts referenced by its releases.
func (h *hostDeployment) save(ctx context.Context) error {
	if err := h.record.validate(h.destination, h.engine.id); err != nil {
		return err
	}
	data, err := json.Marshal(h.record)
	if err != nil {
		return err
	}
	if err := h.store.Save(ctx, data); err != nil {
		return fmt.Errorf("write deployment state for %s: %w", h.project, err)
	}
	h.snapshot = sha256.Sum256(data)
	return nil
}

// stage records enough evidence for a different operator to finish a
// successful activation if the originating laptop disconnects.
func (h *hostDeployment) stage(ctx context.Context, p pendingRelease) error {
	next := &p.Release
	if !p.Rollback {
		if err := next.storeBuilds(ctx); err != nil {
			return err
		}
	}
	env, err := os.ReadFile(filepath.Join(h.work.dir, ".env"))
	if err != nil {
		return err
	}
	override, err := optionalInput(filepath.Join(h.work.dir, "compose.override.yaml"))
	if err != nil {
		return err
	}
	next.DeployedAt = time.Now().UTC().Format(time.RFC3339)
	p.Environment, p.Override, p.Files = env, override, h.work.files
	var superseded []string
	if old := h.record.Pending; old != nil {
		superseded = old.Release.imageTags
	}
	h.record.Pending = &p
	if err := h.save(ctx); err != nil {
		return err
	}
	return h.retireImages(ctx, superseded)
}

// promote rotates the previous distinct release only after successful activation.
func (s *hostRecord) promote() {
	p := s.Pending
	history := &s.History
	if history.Active.Manifest != p.Release.Manifest || history.Active.Inputs != p.Release.Inputs {
		history.Previous = history.Active
	}
	history.Active = p.Release
	s.Environment, s.Override, s.Files = p.Environment, p.Override, p.Files
	// A private release must not let a later checkout republish stale routing defaults.
	s.Withdrawn = s.Withdrawn && p.Release.Domain == ""
	s.PortsWithdrawn = p.WithdrawPorts || s.PortsWithdrawn && p.Release.Publish == ""
	s.Pending = nil
}

// finish makes the verified pending release active. Repeating an unchanged
// deployment keeps the previous distinct release available for rollback.
func (h *hostDeployment) finish(ctx context.Context) (runErr error) {
	// Deploy, resumed activation and rollback all cross this publication boundary.
	defer func() { runErr = afterActivation(runErr) }()
	if h.record.Pending.WithdrawPorts {
		if err := removePortProxy(ctx, h.engine.args, h.project); err != nil {
			return fmt.Errorf("check the published ports with %s and retry %s --publish none: %w", deploymentCommand(h.name, "deploy:status"), deploymentCommand(h.name, "deploy"), err)
		}
	}
	superseded := h.record.History.Previous.imageTags
	h.record.promote()
	history := &h.record.History
	kept := make(map[string]artifact)
	for _, r := range []deploymentRelease{history.Active, history.Previous} {
		names, err := r.buildNames()
		if err != nil {
			return err
		}
		for _, name := range names {
			kept[name] = h.record.Artifacts[name]
		}
	}
	dropped := len(kept) != len(h.record.Artifacts)
	h.record.Artifacts = kept
	if err := h.save(ctx); err != nil {
		return fmt.Errorf("release is running but host history needs recovery. Retry the operation before another change: %w", err)
	}
	if err := h.retireImages(ctx, superseded); err != nil {
		return err
	}
	if dropped {
		digests := make([]string, 0, len(kept))
		for _, a := range kept {
			digests = append(digests, a.Binary)
		}
		if err := h.store.Prune(ctx, digests); err != nil {
			if errors.Is(err, hoststate.ErrCleanupUnconfirmed) {
				return fmt.Errorf("release saved but cleanup needs verification: %w", err)
			}
			deploymentProgress.Infof("Release saved. Could not prune unused builds for %s: %v", h.project, err)
		}
	}
	return nil
}

// recoverPending finalizes only a complete, healthy service set bearing the
// staged release labels. An interrupted rollback needs its own drain checks.
func (h *hostDeployment) recoverPending(ctx context.Context) error {
	pending := h.record.Pending
	if pending == nil {
		return nil
	}
	if pending.Rollback {
		return fmt.Errorf("an interrupted rollback needs attention. Run %s before deploying", deploymentCommand(h.name, "deploy:rollback"))
	}
	r := pending.Release
	// An unchanged App keeps serving even if a repeated migration fails.
	// Its live build ID cannot prove the new migration succeeded.
	if r.Migrates && r.ID == h.record.History.Active.ID {
		return nil
	}
	services, err := inspectDeploymentServices(ctx, h.engine.args, h.project, r.runtimeServices())
	if err != nil {
		return err
	}
	id, _ := r.identifyRelease(services)
	if id != r.ID || !r.servicesReady(services) {
		return nil
	}
	if r.Domain != "" {
		route, err := savedProjectRoute(ctx, h.engine.args, h.project)
		if err != nil {
			return err
		}
		matches, err := r.matchesRoute(route.Domain, route.Upstream)
		if err != nil {
			return err
		}
		if !matches {
			// Activation may have changed the listener before publishing the new route.
			return nil
		}
	}
	if err := h.finish(ctx); err != nil {
		return err
	}
	return fmt.Errorf("recovered the prior release on the host. Run %s again to ship this revision", deploymentCommand(h.name, "deploy"))
}

// pinnedTarget describes the live routing, including a completed withdrawal.
func (h *hostDeployment) pinnedTarget() deploymentTarget {
	return h.target(h.record.History.Active, h.record.Withdrawn)
}

// savedSettings keeps a fresh clone's export and its next deploy on the
// same snapshot. A failed first deployment has no earlier credentials to reuse.
func (s hostRecord) savedSettings() (env, override []byte, files overrideFiles, digest string) {
	if p := s.Pending; s.History.Active.Project == "" && p != nil && !p.Rollback {
		return p.Environment, p.Override, p.Files, p.Release.Inputs
	}
	return s.Environment, s.Override, s.Files, s.History.Active.Inputs
}

// sourceInputs lets an independent checkout reuse the host's settings and
// complete override snapshot. An explicit empty override withdraws that snapshot.
func (h *hostDeployment) sourceInputs(envFile string) error {
	dir := filepath.Join("deploy", h.name)
	env, saved, files, _ := h.record.savedSettings()
	if envFile != "" || len(env) == 0 {
		path := envFile
		if path == "" {
			path = filepath.Join(dir, ".env")
		}
		data, err := optionalInput(path)
		if err != nil {
			return err
		}
		if envFile != "" && len(data) == 0 {
			return fmt.Errorf("expected production settings in %s", path)
		}
		env = data
	}
	env = h.record.retryDatabaseSettings(env)
	override, err := optionalInput(filepath.Join(dir, "compose.override.yaml"))
	if err != nil {
		return err
	}
	if override == nil {
		if err := checkManagedMounts(saved); err != nil {
			return err
		}
		return h.prepareWork(env, saved, files)
	}
	if len(override) == 0 {
		return h.prepareWork(env, nil, nil)
	}
	files, err = collectOverrideFiles(dir, override)
	if err != nil {
		return err
	}
	return h.prepareWork(env, override, files)
}
