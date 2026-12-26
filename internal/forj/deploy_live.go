package forj

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"maps"
	"slices"

	"gopkg.in/yaml.v3"
)

const deploymentBuildLabel = "dev.goforj.build"

// stampBuilds identifies each managed service without putting secrets or their
// fingerprints on Docker. A change to one App leaves its siblings untouched.
func (s *deploymentStack) stampBuilds(active deploymentRelease) error {
	s.generation = rand.Text()
	if active.Generation != "" {
		inputs, err := releaseInputs()
		if err != nil {
			return err
		}
		if inputs == active.Inputs {
			s.generation = active.Generation
		}
	}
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
		builds[name] = fmt.Sprintf("%x", sha256.Sum256(append([]byte(s.generation), spec...)))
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

// liveRelease accounts for scaled services, partial replacements and older
// containers. Missing services cannot prove which release a rollback would replace.
func liveRelease(services []serviceStatus, expected []string) (string, string) {
	builds := make(map[string]string, len(expected))
	for _, service := range services {
		if service.State == "missing" || !slices.Contains(expected, service.Service) {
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
	if len(builds) != len(expected) {
		return "", "incomplete"
	}
	return buildSetID(builds), ""
}

// inspectRelease uses the same service selection as status, including stopped containers.
func (r deploymentRelease) inspectRelease(ctx context.Context, args []string) (string, string, error) {
	services, err := inspectDeploymentServices(ctx, args, r.Project, r.runtimeServices())
	if err != nil {
		return "", "", fmt.Errorf("verify the release on the Docker host: %w", err)
	}
	id, state := liveRelease(services, r.runtimeServices())
	if r.ID == "" && state == "unverified" && !slices.ContainsFunc(services, func(s serviceStatus) bool { return s.build != "" }) {
		state = "legacy"
	}
	return id, state, nil
}

// releaseMismatch names the safe recovery path without recommending a stale restore.
func (r deploymentRelease) releaseMismatch(id, state string) error {
	if state != "" || r.ID == "" {
		return fmt.Errorf("cannot verify the live release of %s. Check forj deploy:status and deploy the intended revision with forj deploy", r.Project)
	}
	if id != r.ID {
		return fmt.Errorf("the host is running %.12s. This checkout last deployed %.12s. Use the checkout that deployed the live release or run forj deploy with the intended revision", id, r.ID)
	}
	return nil
}

// forUpdate prevents a stale checkout from using its own history for automatic
// recovery or offering an older build as the predecessor of the next deployment.
func (h deploymentHistory) forUpdate(ctx context.Context, engine deploymentEngine, project string) (deploymentHistory, error) {
	if h.Active.Project != project || h.Active.Daemon != engine.id || h.Active.ID == "" {
		return deploymentHistory{}, nil
	}
	id, state, err := h.Active.inspectRelease(ctx, engine.args)
	if err != nil {
		return deploymentHistory{}, err
	}
	if h.Active.releaseMismatch(id, state) != nil {
		deploymentProgress.Infof("The host no longer matches this checkout. Starting a new release history without automatic rollback.")
		return deploymentHistory{}, nil
	}
	return h, nil
}

// verifyLiveRollback allows an interrupted switch only after the proxy and the
// temporary container have both identified this specific rollback.
func (h deploymentHistory) verifyLiveRollback(id, state string, pending bool) error {
	if pending && (state == "missing" || id != "" && id == h.Previous.ID) {
		return nil
	}
	return h.Active.releaseMismatch(id, state)
}
