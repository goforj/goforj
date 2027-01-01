package deploy

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"goforj.dev/internal/compose"
	"gopkg.in/yaml.v3"
)

const deploymentBuildLabel = "dev.goforj.build"

// stampBuilds identifies each managed service without putting secrets or their
// fingerprints on Docker. Rebuilding one App leaves its siblings untouched.
func (s *deploymentStack) stampBuilds(active deploymentRelease) error {
	s.generation = rand.Text()
	if active.Generation != "" {
		inputs, err := s.work.inputs()
		if err != nil {
			return err
		}
		// After an App is retired its stopped container may still exist. An
		// older checkout must no longer recognize the surviving Apps as its own.
		if inputs == active.Inputs && slices.Equal(active.Apps, slices.Sorted(maps.Keys(s.Apps))) {
			s.generation = active.Generation
		}
	}
	return s.labelBuilds(s.generation)
}

// labelBuilds lets a copied bundle identify its own services without the source checkout's history.
func (s *deploymentStack) labelBuilds(generation string) error {
	builds := make(map[string]string, len(s.Apps))
	for name, service := range s.Services {
		if _, app := s.Apps[name]; !app && name != portProxyService {
			continue
		}
		labels, _ := service["labels"].(map[string]string)
		if labels == nil {
			labels = make(map[string]string)
			service["labels"] = labels
		}
		delete(labels, deploymentBuildLabel)
		spec, err := yaml.Marshal(service)
		if err != nil {
			return err
		}
		builds[name] = fmt.Sprintf("%x", sha256.Sum256(append([]byte(generation), spec...)))
		labels[deploymentBuildLabel] = builds[name]
	}
	s.releaseID = buildSetID(builds)
	return nil
}

// buildSetID uses full identities for decisions. Only display values are abbreviated.
func buildSetID(builds map[string]string) string {
	digest := sha256.New()
	for _, name := range slices.Sorted(maps.Keys(builds)) {
		fmt.Fprintf(digest, "%s=%s\n", name, builds[name])
	}
	return fmt.Sprintf("%x", digest.Sum(nil))
}

// activeApp excludes stopped Apps and the Project's transport proxy. An App can
// also be named forj-ports when the Project has no published listeners.
func (s serviceStatus) activeApp() bool {
	return !s.portProxy && (s.State == "running" || s.State == "restarting" || s.State == "paused")
}

// checkRetiredApps prevents a renamed worker or scheduler from running twice.
// Only an App label or matching host history establishes ownership. Overrides,
// migrations and independent Compose services must stay under operator control.
func checkRetiredApps(services []serviceStatus, planned, previous []string) error {
	var names, ids []string
	for _, svc := range services {
		if !svc.activeApp() || slices.Contains(planned, svc.Service) {
			continue
		}
		if svc.build == "" && !slices.Contains(previous, svc.Service) {
			continue
		}
		if !slices.Contains(names, svc.Service) {
			names = append(names, svc.Service)
		}
		ids = append(ids, svc.ID)
	}
	if len(ids) > 0 {
		return fmt.Errorf("active Apps absent from this deployment: %s. Keep them in the Project or run docker stop %s on the Docker host and retry", strings.Join(names, ", "), strings.Join(ids, " "))
	}
	return nil
}

// liveRelease accounts for scaled services, partial replacements and older
// containers. Missing services cannot prove which release a rollback would replace.
func liveRelease(services []serviceStatus, expected []string) (string, string) {
	builds := make(map[string]string, len(expected))
	for _, service := range services {
		if service.State == "missing" {
			continue
		}
		if !slices.Contains(expected, service.Service) && (!service.activeApp() || service.build == "") {
			continue
		}
		if !validDockerID(service.build) {
			return "", "unverified"
		}
		if prev := builds[service.Service]; prev != "" && prev != service.build {
			return "", "mixed"
		}
		builds[service.Service] = service.build
	}
	if len(builds) == 0 {
		return "", "missing"
	}
	for _, name := range expected {
		if _, present := builds[name]; !present {
			return "", "incomplete"
		}
	}
	return buildSetID(builds), ""
}

// identifyRelease compares the App and transport services with a single live snapshot.
func (r deploymentRelease) identifyRelease(services []serviceStatus) (string, string) {
	for _, service := range services {
		if !r.matchesArtifact(service) {
			return "", "unverified"
		}
	}
	return liveRelease(services, r.runtimeServices())
}

// matchesArtifact distinguishes a container's inherited image label from the
// build label Compose applies even when a local image tag was moved.
func (r deploymentRelease) matchesArtifact(service serviceStatus) bool {
	expected := r.artifactLabels[service.build]
	return expected == "" || service.artifact == expected
}

// verifyLive prevents a stale checkout from changing a release owned by another deployment.
// A stack removed by down can still be restarted or have its HTTPS route withdrawn.
func (r deploymentRelease) verifyLive(ctx context.Context, args []string) error {
	if len(r.Apps) == 0 {
		return nil
	}
	services, err := inspectDeploymentServices(ctx, args, r.Project, r.runtimeServices())
	if err != nil {
		return err
	}
	return r.verifyServices(services)
}

// verifyServices checks the same snapshot used to select the container for a mutating App command.
func (r deploymentRelease) verifyServices(services []serviceStatus) error {
	id, state := r.identifyRelease(services)
	if state == "missing" {
		return nil
	}
	// A partial down may have removed some services. Check every surviving replica
	// against the saved manifest without weakening the full-set check for rollback.
	if state == "incomplete" && r.ID != "" {
		manifest, err := r.parsedManifest()
		if err != nil {
			return fmt.Errorf("read deployment service labels: %w", err)
		}
		if err := manifest.checkServiceBuilds(services); err != nil {
			return fmt.Errorf("%w. Check %s", err, deploymentCommand(r.target, "deploy:status"))
		}
		return nil
	}
	return r.releaseMismatch(id, state)
}

// inspectForMutation protects detached migrations that outlive a canceled
// Docker wait. Only the binding can identify which services run migrations.
func inspectForMutation(ctx context.Context, args []string, binding compose.Binding) ([]serviceStatus, error) {
	services, err := inspectDeploymentServices(ctx, args, binding.Project, nil)
	if err != nil {
		return nil, err
	}
	return services, checkActiveMigrations(services, binding)
}

// checkActiveMigrations guards App writes and service changes using the same
// container snapshot that identifies the release.
func checkActiveMigrations(services []serviceStatus, binding compose.Binding) error {
	for _, service := range services {
		if service.activeApp() && slices.Contains(binding.Migrations, service.Service) {
			return fmt.Errorf("migration %s is still %s on %s. Wait for it to finish before retrying", service.Service, service.State, binding.Project)
		}
	}
	return nil
}

// inspectBundle checks the manifest before contacting Docker and returns full
// IDs so an App command runs on the replica whose build was just verified.
func (d selectedDeployment) inspectBundle(ctx context.Context) ([]serviceStatus, error) {
	raw, err := os.ReadFile(d.Files[0])
	if err != nil {
		return nil, err
	}
	output, err := proxyDocker(ctx, nil, append(serviceQuery(d.Project), "--no-trunc")...)
	if err != nil {
		return nil, err
	}
	services, err := deploymentServices(output, nil)
	if err != nil {
		return nil, err
	}
	if err := checkActiveMigrations(services, d.Binding); err != nil {
		return nil, err
	}
	if err := checkServiceBuilds(raw, services); err != nil {
		return nil, fmt.Errorf("%w. Use the bundle matching the live release", err)
	}
	return services, nil
}

// checkServiceBuilds ignores stopped orphans but checks stopped services that Compose could start.
func checkServiceBuilds(raw []byte, services []serviceStatus) error {
	var manifest releaseManifest
	if err := yaml.Unmarshal(raw, &manifest); err != nil {
		return fmt.Errorf("read deployment service labels: %w", err)
	}
	return manifest.checkServiceBuilds(services)
}

// checkServiceBuilds enforces the same label checks for a host release and a portable bundle.
func (manifest releaseManifest) checkServiceBuilds(services []serviceStatus) error {
	for _, service := range services {
		if service.State == "missing" {
			continue
		}
		spec, planned := manifest.Services[service.Service]
		if !planned && !service.activeApp() && !service.portProxy {
			continue
		}
		if service.build != spec.Labels[deploymentBuildLabel] {
			return fmt.Errorf("the live %s service differs from this deployment", service.Service)
		}
	}
	return nil
}

// releaseMismatch names the safe recovery path without recommending a stale restore.
func (r deploymentRelease) releaseMismatch(id, state string) error {
	if state != "" || r.ID == "" {
		return fmt.Errorf("cannot verify the live release of %s. Check %s and inspect services with %s ps -a", r.Project, deploymentCommand(r.target, "deploy:status"), runtimePrefix(r.target))
	}
	if id != r.ID {
		return fmt.Errorf("the host is running %.12s but the recorded release is %.12s. Inspect %s and verify the deployment state volume before retrying", id, r.ID, deploymentCommand(r.target, "deploy:status"))
	}
	return nil
}

// forUpdate preserves recovery across a deliberate down, but refuses to
// displace a release whose host record no longer matches its containers.
func (s hostRecord) forUpdate(ctx context.Context, engine deploymentEngine, project string, planned []string) (deploymentHistory, error) {
	h := s.History
	if h.Active.Project != "" && (h.Active.Project != project || h.Active.Daemon != engine.id) {
		return deploymentHistory{}, errors.New("the release history belongs to another Project or Docker daemon")
	}
	services, err := inspectDeploymentServices(ctx, engine.args, project, h.Active.runtimeServices())
	if err != nil {
		return deploymentHistory{}, fmt.Errorf("verify the release on the Docker host: %w", err)
	}
	if err := checkRetiredApps(services, planned, h.Active.Apps); err != nil {
		return deploymentHistory{}, err
	}
	if p := s.Pending; p != nil && !p.Rollback && p.Release.Project == project && p.Release.Daemon == engine.id && matchesReleases(services, h.Active, p.Release) {
		return h, nil
	}
	if h.Active.ID == "" {
		if slices.ContainsFunc(services, func(s serviceStatus) bool {
			return s.State != "missing" && (s.build != "" || slices.Contains(planned, s.Service))
		}) {
			return deploymentHistory{}, fmt.Errorf("cannot verify the managed services of %s without their host release history. Restore the deployment state volume before deploying", project)
		}
		return deploymentHistory{}, nil
	}
	id, state := h.Active.identifyRelease(services)
	if state != "missing" {
		if err := h.Active.releaseMismatch(id, state); err != nil {
			return deploymentHistory{}, err
		}
	}
	return h, nil
}

// verifyLiveRollback accepts a partial switch only for a saved rollback or
// a verified handoff, and only when surviving Apps match the recorded releases.
func (h deploymentHistory) verifyLiveRollback(id, state string, pending bool, services []serviceStatus) error {
	if pending {
		if state == "missing" || id != "" && id == h.Previous.ID {
			return nil
		}
		if id != h.Active.ID && matchesReleases(services, h.Active, h.Previous) {
			return nil
		}
	}
	return h.Active.releaseMismatch(id, state)
}

// matchesReleases recognizes interrupted activation in either direction.
// Each surviving service must belong to the same App in a recorded release.
func matchesReleases(services []serviceStatus, first, second deploymentRelease) bool {
	active, err := first.parsedManifest()
	if err != nil {
		return false
	}
	previous, err := second.parsedManifest()
	if err != nil {
		return false
	}
	expected := append(slices.Clone(first.runtimeServices()), second.runtimeServices()...)
	matched := false
	for _, svc := range services {
		if svc.State == "missing" {
			continue
		}
		if !slices.Contains(expected, svc.Service) {
			if svc.build != "" && (svc.activeApp() || svc.portProxy) {
				return false
			}
			continue
		}
		current := active.Services[svc.Service].Labels[deploymentBuildLabel]
		prior := previous.Services[svc.Service].Labels[deploymentBuildLabel]
		if !validDockerID(svc.build) || !(svc.build == current && first.matchesArtifact(svc) || svc.build == prior && second.matchesArtifact(svc)) {
			return false
		}
		matched = true
	}
	return matched
}
