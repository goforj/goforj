package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"goforj.dev/project"
	"gopkg.in/yaml.v3"
)

// inspectUnboundRoute checks for an unfinished withdrawal or a route added by another checkout.
func (s *deploymentStatus) inspectUnboundRoute(ctx context.Context, args []string, active deploymentRelease) error {
	if s.LiveState == "different" {
		proxy, err := managedHostProxy(ctx, args)
		if err != nil || proxy.name != proxyContainer || !proxy.running {
			return err
		}
	} else if pending, err := active.pendingWithdrawal(ctx, args, s.Domain); err != nil || !pending {
		return err
	}
	if err := s.inspectIngress(ctx, args); err != nil {
		return err
	}
	if s.Domain != "" {
		s.resolveRoute(inspectIngressEndpoints(ctx, args, s.Project))
	} else if s.LiveState != "different" {
		s.routeHint = fmt.Sprintf("Route withdrawn. Run %s again after active requests finish to disconnect the proxy.", deploymentCommand(s.Target, "deploy:unroute"))
	}
	return nil
}

// inspect overlaps the independent container and route queries after verifying the Docker host.
func (s *deploymentStatus) inspect(ctx context.Context, args, apps []string) error {
	var checks sync.WaitGroup
	var ingressErr error
	var endpoints ingressEndpoints
	if s.Domain != "" {
		checks.Go(func() { ingressErr = s.inspectIngress(ctx, args) })
		checks.Go(func() { endpoints = inspectIngressEndpoints(ctx, args, s.Project) })
	}
	services, err := inspectDeploymentServices(ctx, args, s.Project, apps)
	inspectRestarts(ctx, args, apps, services)
	checks.Wait()
	s.Services = services
	s.resolveRoute(endpoints)
	return errors.Join(err, ingressErr)
}

// resolveRoute pairs the container snapshot with the registry's actual upstream.
func (s *deploymentStatus) resolveRoute(endpoints ingressEndpoints) {
	if s.Ingress == "managed" {
		var web []string
		for _, svc := range s.Services {
			if svc.Service == project.DefaultAppName && svc.State == "running" && svc.ID != "" {
				web = append(web, svc.ID)
			}
		}
		s.RouteState = endpoints.routeState(web)
		if !strings.HasPrefix(s.Upstream, webAlias(s.Project)+":") {
			s.RouteState = "handoff"
		}
	} else if s.Ingress == "unavailable" {
		s.RouteState = "unavailable"
	}
}

// inspectRestarts also checks workers without a health signal between brief restart cycles.
// A container may disappear between queries, so keep the original observation if inspection fails.
func inspectRestarts(ctx context.Context, args, apps []string, services []serviceStatus) {
	var restarting []*serviceStatus
	cmd := []string{"inspect", "--type", "container", "--format", "{{.RestartCount}}", "--"}
	for i := range services {
		svc := &services[i]
		unchecked := svc.State == "running" && svc.Health == "" && slices.Contains(apps, svc.Service)
		if svc.ID != "" && (svc.State == "restarting" || unchecked) {
			restarting = append(restarting, svc)
			cmd = append(cmd, svc.ID)
		}
	}
	if len(restarting) == 0 {
		return
	}
	raw, err := proxyDocker(ctx, args, cmd...)
	counts := strings.Fields(raw)
	if err != nil || len(counts) != len(restarting) {
		return
	}
	for i, svc := range restarting {
		if n, err := strconv.Atoi(counts[i]); err == nil && n >= 0 {
			svc.RestartCount = &n
		}
	}
}

// serviceQuery selects only the Compose labels and runtime fields needed for release checks and App commands.
func serviceQuery(project string) []string {
	const format = `{"project":{{json (.Label "com.docker.compose.project")}},` +
		`"id":{{json .ID}},` +
		`"service":{{json (.Label "com.docker.compose.service")}},` +
		`"state":{{json .State}},` +
		`"status":{{json .Status}},` +
		`"ports":{{json .Ports}},` +
		`"oneoff":{{json (.Label "com.docker.compose.oneoff")}},` +
		`"build":{{json (.Label "dev.goforj.build")}},` +
		`"artifact":{{json (.Label "` + artifactLabel + `")}},` +
		`"proxy":{{json (.Label "dev.goforj.ports")}}}`
	return []string{"ps", "-a", "--filter", "label=com.docker.compose.project=" + project, "--format", format}
}

// inspectDeploymentServices shares a single Docker snapshot between release and health checks.
func inspectDeploymentServices(ctx context.Context, args []string, project string, apps []string) ([]serviceStatus, error) {
	raw, err := proxyDocker(ctx, args, serviceQuery(project)...)
	if err != nil {
		return nil, err
	}
	return deploymentServices(raw, apps)
}

// observeRelease compares running containers with the release recorded on their Docker host.
func (s *deploymentStatus) observeRelease(active deploymentRelease) {
	id, state := active.identifyRelease(s.Services)
	// Only suggest up if that operation would accept the surviving replicas.
	s.canRestoreMissing = state == "incomplete" && active.verifyServices(s.Services) == nil
	if state == "unverified" {
		// Only up can repair a moved image when the deployment still owns
		// every container. A different build set needs operator inspection.
		owner, _ := liveRelease(s.Services, active.runtimeServices())
		s.imageMismatch = owner != "" && owner == active.ID
	}
	s.liveID = id
	s.LiveState = state
	if id != "" {
		s.LiveRelease = id[:12]
		s.LiveState = "different"
		if id == active.ID {
			s.LiveState = "current"
		}
	}
}

// inspectIngress checks the certificate only after identifying the Project's route.
func (s *deploymentStatus) inspectIngress(ctx context.Context, args []string) error {
	route, err := savedProjectRoute(ctx, args, s.Project)
	if err == nil && route.Domain != "" {
		s.Domain = route.Domain
		s.Upstream = route.Upstream
		if route.legacy {
			s.Ingress = "legacy Caddy"
			return nil
		}
		s.Ingress = "managed"
		stack := deploymentStack{Name: s.Project, Domain: s.Domain}
		s.Certificate, err = stack.certificate(ctx, args)
		return err
	}
	if s.Domain == "" {
		return err
	}
	s.Ingress = "unavailable"
	if err == nil {
		// The registry confirmed absence. A stopped proxy cannot make that claim.
		s.routeHint = fmt.Sprintf("To finish removing the route, retry %s. To restore public HTTPS, run %s.", deploymentCommand(s.Target, "deploy:unroute"), deploymentCommand(s.Target, "deploy"))
	}
	return nil
}

// certificate reports the certificate served by ingress itself, independently of public DNS.
func (s deploymentStack) certificate(ctx context.Context, args []string) (*deploymentCertificate, error) {
	raw, err := proxyDocker(ctx, args, "exec", proxyContainer, "ingress", "status", "--domain", s.Domain)
	if err != nil {
		// A newly registered route may still be waiting for a certificate.
		return nil, nil
	}
	var cert deploymentCertificate
	if err := json.Unmarshal([]byte(raw), &cert); err != nil {
		return nil, fmt.Errorf("read ingress certificate: %w", err)
	}
	if cert.Expires.IsZero() {
		return nil, errors.New("read ingress certificate: missing expiry")
	}
	return &cert, nil
}

// waitCertificate allows brief issuance delays without making DNS a prerequisite for a healthy deployment.
func (s deploymentStack) waitCertificate(ctx context.Context, args []string) *deploymentCertificate {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	for delay := 500 * time.Millisecond; ; delay *= 2 {
		if cert, err := s.certificate(ctx, args); cert != nil || err != nil {
			return cert
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
	}
}

// deploymentServices reports missing Apps after compose down and excludes transient run containers.
func deploymentServices(raw string, apps []string) ([]serviceStatus, error) {
	services := []serviceStatus{}
	for line := range strings.Lines(raw) {
		var row struct {
			serviceStatus
			Project  string `json:"project"`
			Build    string `json:"build"`
			Artifact string `json:"artifact"`
			OneOff   string `json:"oneoff"`
			Proxy    string `json:"proxy"`
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			return nil, fmt.Errorf("read Docker services: %w", err)
		}
		if strings.EqualFold(row.OneOff, "true") {
			continue
		}
		row.project = row.Project
		row.build = row.Build
		row.artifact = row.Artifact
		row.portProxy = row.Service == portProxyService && row.Proxy != "" && row.Proxy == row.Project
		switch {
		case strings.HasSuffix(row.Status, "(healthy)"):
			row.Health = "healthy"
		case strings.HasSuffix(row.Status, "(unhealthy)"):
			row.Health = "unhealthy"
		case strings.HasSuffix(row.Status, "(health: starting)"):
			row.Health = "starting"
		}
		services = append(services, row.serviceStatus)
	}
	for _, app := range apps {
		if !slices.ContainsFunc(services, func(s serviceStatus) bool { return s.Service == app }) {
			services = append(services, serviceStatus{Service: app, State: "missing"})
		}
	}
	slices.SortFunc(services, func(a, b serviceStatus) int { return strings.Compare(a.Service, b.Service) })
	return services, nil
}

// resolveAccess pairs live loopback mappings with the last release's HTTP ports for text and JSON.
// Missing or older manifests still allow service inspection without guessing a URL.
func (s *deploymentStatus) resolveAccess(ctx context.Context, host string, release deploymentRelease) {
	var manifest releaseManifest
	if yaml.Unmarshal([]byte(release.Manifest), &manifest) != nil {
		return
	}
	// Network membership alone cannot prove that the route reaches the saved listener.
	if s.RouteState == "connected" && s.liveID != "" && s.liveID == release.ID {
		port := manifest.Services[project.DefaultAppName].Environment["API_HTTP_PORT"]
		if port != "" && s.Upstream != webAlias(s.Project)+":"+port {
			s.RouteState = "wrong-port"
			s.routeHint = fmt.Sprintf("The App listens on port %s. Run %s to restore the route.", port, deploymentCommand(s.Target, "deploy"))
		}
	}
	for _, name := range release.Apps {
		port := manifest.Services[name].Environment["API_HTTP_PORT"]
		if warning := s.Listeners.httpWarning(name, port); warning != "" {
			s.httpWarnings = append(s.httpWarnings, warning)
		}
	}
	s.noHTTP = len(release.Apps) > 0 && !slices.ContainsFunc(release.Apps, func(app string) bool {
		service, exists := manifest.Services[app]
		return !exists || service.Environment["API_HTTP_PORT"] != ""
	})
	var forwards []string
	for i := range s.Services {
		svc := &s.Services[i]
		if svc.State != "running" || !slices.Contains(release.Apps, svc.Service) {
			continue
		}
		port := manifest.Services[svc.Service].Environment["API_HTTP_PORT"]
		if port == "" {
			continue
		}
		if s.Ingress == "external" {
			svc.InternalPort = port
			continue
		}
		for mapping := range strings.SplitSeq(svc.Ports, ",") {
			endpoint, target, ok := strings.Cut(strings.TrimSpace(mapping), "->")
			if ok && target == port+"/tcp" && deploymentLoopback(endpoint) {
				svc.HTTPAddresses = append(svc.HTTPAddresses, endpoint)
				forwards = append(forwards, endpoint)
			}
		}
	}
	s.Tunnel = deploymentTunnel(ctx, host, forwards)
}
