package forj

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"goforj.dev/command"
	"goforj.dev/internal/compose"
	"gopkg.in/yaml.v3"
)

// DeployStatusCmd inspects the saved production destination without building or starting services.
type DeployStatusCmd struct {
	JSON bool
	Logs bool
}

// Define keeps potentially sensitive log lines out of structured status reports.
func (c *DeployStatusCmd) Define(cmd *command.Command) {
	cmd.Name("deploy:status").Summary("Show production services, HTTPS and the last two releases from this checkout")
	cmd.Description(`Run this in the checkout that deployed the Project.
  forj deploy:status
  forj deploy:status --logs
  forj deploy:status --json

The report combines live Docker state with this checkout's release history.
Check each service's health in JSON. The command can inspect a stopped App.
Logs can contain private data and cannot be combined with --json.`)
	cmd.Flag(&c.JSON).Help("Print the deployment status as JSON")
	cmd.Flag(&c.Logs).Help("Include the last 20 log lines per container")
}

type deploymentStatus struct {
	Listeners     deploymentListeners `json:"listeners,omitempty"`
	rollback      string
	rollingBack   bool
	noHTTP        bool
	SchemaVersion int                    `json:"schema_version"`
	Project       string                 `json:"project"`
	Host          string                 `json:"host"`
	Domain        string                 `json:"domain,omitempty"`
	Ingress       string                 `json:"ingress"`
	Upstream      string                 `json:"upstream,omitempty"`
	Tunnel        string                 `json:"tunnel,omitempty"`
	Certificate   *deploymentCertificate `json:"certificate,omitempty"`
	Services      []serviceStatus        `json:"services"`
	Current       releaseStatus          `json:"current"`
	Previous      *releaseStatus         `json:"previous,omitempty"`
}

type deploymentCertificate struct {
	Issuer  string    `json:"issuer"`
	Expires time.Time `json:"expires"`
}

type serviceStatus struct {
	ID            string   `json:"id,omitempty"`
	Service       string   `json:"service"`
	State         string   `json:"state"`
	Status        string   `json:"status,omitempty"`
	Health        string   `json:"health,omitempty"`
	Ports         string   `json:"ports,omitempty"`
	InternalPort  string   `json:"internal_port,omitempty"`
	HTTPAddresses []string `json:"http_addresses,omitempty"`
}

type releaseStatus struct {
	ID         string `json:"id"`
	Revision   string `json:"revision,omitempty"`
	DeployedAt string `json:"deployed_at,omitempty"`
}

// summary excludes environment fingerprints and the full Compose descriptors from status.
func (r deploymentRelease) summary() releaseStatus {
	digest := sha256.Sum256([]byte(r.Manifest))
	return releaseStatus{ID: fmt.Sprintf("%x", digest[:6]), Revision: r.Revision, DeployedAt: r.DeployedAt}
}

// Run checks the daemon identity before displaying the checkout's history beside live state.
func (c *DeployStatusCmd) Run(ctx context.Context) error {
	if c.JSON && c.Logs {
		return errors.New("choose --logs or --json")
	}
	target, err := deploymentDestination()
	if err != nil {
		return err
	}
	h, err := readDeploymentHistory()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	args, err := target.verifiedDocker(ctx, h.Active)
	if err != nil {
		return err
	}
	host := DeploymentTargetLabel(target.Host)
	if c.JSON && target.Host == "" {
		// Keep the original machine-readable value for Docker-selected targets.
		host = "active Docker context"
	}
	status := deploymentStatus{SchemaVersion: 1, Project: target.Project, Host: host, Domain: target.Domain, Ingress: target.Ingress, Current: h.Active.summary()}
	if h.Active.Publish != "" {
		status.Listeners, err = parseDeploymentListeners(strings.Split(h.Active.Publish, ","), h.Active.Apps)
		if err != nil {
			return fmt.Errorf("read saved ports: %w", err)
		}
	}
	if status.Ingress == "" {
		status.Ingress = "loopback"
	}
	if h.Previous.Project == target.Project && h.Previous.Daemon == h.Active.Daemon {
		prior := h.Previous.summary()
		status.Previous = &prior
	}
	if err := status.inspect(ctx, args, h.Active.runtimeServices()); err != nil {
		return err
	}
	status.resolveAccess(target.Host, h.Active)
	if c.JSON {
		return json.NewEncoder(os.Stdout).Encode(status)
	}
	if status.Previous != nil {
		if status.needsRouteRepair() {
			pending, err := h.Previous.pendingRollback(ctx, args, status.Upstream)
			if err != nil {
				return err
			}
			status.rollingBack = pending != ""
		}
		status.rollback = status.rollbackHint(h, target)
	}
	status.print(os.Stdout, h.Active.runtimeServices())
	if c.Logs {
		for _, svc := range status.Services {
			if svc.ID == "" {
				continue
			}
			fmt.Printf("\n%s logs · %s\n", svc.Service, svc.ID)
			cmd := compose.Docker(ctx, args, "logs", "--tail", "20", svc.ID)
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("logs for %s: %w", svc.Service, err)
			}
		}
	}
	return nil
}

// inspect overlaps the independent container and route queries after verifying the Docker host.
func (s *deploymentStatus) inspect(ctx context.Context, args, apps []string) error {
	var checks sync.WaitGroup
	var ingressErr error
	if s.Domain != "" {
		checks.Go(func() { ingressErr = s.inspectIngress(ctx, args) })
	}
	raw, err := proxyDocker(ctx, args, "ps", "-a", "--filter", "label=com.docker.compose.project="+s.Project, "--format", `{"id":{{json .ID}},"service":{{json (.Label "com.docker.compose.service")}},"state":{{json .State}},"status":{{json .Status}},"ports":{{json .Ports}},"oneoff":{{json (.Label "com.docker.compose.oneoff")}}}`)
	if err == nil {
		s.Services, err = deploymentServices(raw, apps)
	}
	checks.Wait()
	return errors.Join(err, ingressErr)
}

// inspectIngress checks the certificate only after identifying the Project's route.
func (s *deploymentStatus) inspectIngress(ctx context.Context, args []string) error {
	s.Ingress = "unavailable"
	stack := deploymentStack{Name: s.Project, Domain: s.Domain}
	upstream, err := stack.activeUpstream(ctx, args)
	if err == nil && upstream != "" {
		s.Ingress = "managed"
		s.Upstream = upstream
		s.Certificate, err = stack.certificate(ctx, args)
		return err
	}
	if hasLegacyProxy(ctx, args) {
		s.Ingress = "legacy Caddy"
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
			OneOff string `json:"oneoff"`
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			return nil, fmt.Errorf("read Docker services: %w", err)
		}
		if strings.EqualFold(row.OneOff, "true") {
			continue
		}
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

// needsRouteRepair identifies routes that starting the Compose services alone cannot restore.
func (s deploymentStatus) needsRouteRepair() bool {
	return s.Domain != "" && s.Ingress != "legacy Caddy" && !strings.HasPrefix(s.Upstream, s.Project+"-web:")
}

// rollbackHint distinguishes resuming a rollback from interrupting an unrelated deployment.
func (s deploymentStatus) rollbackHint(h deploymentHistory, target deploymentTarget) string {
	if err := h.checkRollback(target); err != nil {
		return strings.TrimPrefix(err.Error(), "automatic rollback is ")
	}
	if s.needsRouteRepair() && !s.rollingBack {
		return "reconcile the HTTPS route first"
	}
	return "forj deploy:rollback"
}

// print distinguishes observed container state from checkout-local release records.
func (s deploymentStatus) print(out io.Writer, apps []string) {
	fmt.Fprintf(out, "%s · production · %s\n", s.Project, s.Host)
	for _, svc := range s.Services {
		state := svc.Status
		if state == "" {
			state = svc.State
		}
		fmt.Fprintln(out, strings.TrimRight(fmt.Sprintf("  %-18s %s  %s", svc.Service, state, svc.Ports), " "))
	}
	if s.Domain != "" {
		fmt.Fprintf(out, "HTTPS    https://%s  %s\n", s.Domain, strings.TrimSpace(s.Ingress+"  "+s.Upstream))
		if s.Certificate != nil {
			fmt.Fprintf(out, "TLS      %s · expires %s\n", s.Certificate.Issuer, s.Certificate.Expires.UTC().Format(time.RFC3339))
		} else if s.Ingress == "managed" && !s.needsRouteRepair() {
			fmt.Fprintln(out, "TLS      certificate unavailable. Check DNS and ports 80 and 443, then retry forj deploy:status")
		}
	} else if !s.noHTTP {
		fmt.Fprintln(out, "Ingress ", s.Ingress)
	}
	s.printAccess(out)
	if len(s.Listeners) > 0 {
		fmt.Fprintln(out, "Configured ports")
		s.Listeners.print(out)
	}
	fmt.Fprintln(out, "Release history in this checkout")
	for i, r := range []*releaseStatus{&s.Current, s.Previous} {
		if r != nil {
			fmt.Fprintln(out, strings.TrimRight(fmt.Sprintf("  %-9s %s  %s  %s", []string{"Current", "Previous"}[i], r.ID, r.DeployedAt, r.Revision), " "))
		}
	}
	if s.rollback != "" {
		fmt.Fprintln(out, "Rollback", s.rollback)
	}
	s.printRecovery(out, apps)
	if slices.ContainsFunc(s.Services, func(svc serviceStatus) bool { return svc.ID != "" }) {
		fmt.Fprintln(out, "Logs     forj deploy:status --logs")
	}
}

// printRecovery prioritizes repairing ingress when restarting an App would leave HTTPS unavailable.
func (s deploymentStatus) printRecovery(out io.Writer, apps []string) {
	if s.rollingBack {
		return
	}
	if s.needsRouteRepair() {
		fmt.Fprintln(out, "Repair   forj deploy  (use the intended checkout if no deployment is in progress)")
		return
	}
	for _, app := range apps {
		if !slices.ContainsFunc(s.Services, func(svc serviceStatus) bool {
			return svc.Service == app && svc.State != "missing" && svc.State != "exited" && svc.State != "created"
		}) {
			fmt.Fprintln(out, "Start    forj --env production up")
			return
		}
	}
}

// resolveAccess pairs live loopback mappings with the last release's HTTP ports for text and JSON.
// Missing or older manifests still allow service inspection without guessing a URL.
func (s *deploymentStatus) resolveAccess(host string, release deploymentRelease) {
	var manifest releaseManifest
	if yaml.Unmarshal([]byte(release.Manifest), &manifest) != nil {
		return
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
	s.Tunnel = deploymentTunnel(host, forwards)
}

// printAccess distinguishes private Docker host URLs from public HTTPS.
func (s deploymentStatus) printAccess(out io.Writer) {
	for _, svc := range s.Services {
		if svc.InternalPort != "" {
			fmt.Fprintf(out, "HTTP     %s · internal port %s\n", svc.Service, svc.InternalPort)
		}
		for _, endpoint := range svc.HTTPAddresses {
			fmt.Fprintf(out, "HTTP     %s · http://%s (Docker host)\n", svc.Service, endpoint)
		}
	}
	if s.Tunnel != "" {
		fmt.Fprintln(out, "Tunnel  ", s.Tunnel)
	}
}
