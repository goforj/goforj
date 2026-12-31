package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"goforj.dev/command"
	"goforj.dev/internal/compose"
	"goforj.dev/project"
	"gopkg.in/yaml.v3"
)

// StatusCmd inspects the saved production destination without building or starting services.
type StatusCmd struct {
	Target string
	JSON   bool
	Logs   bool
}

// Define keeps potentially sensitive log lines out of structured status reports.
func (c *StatusCmd) Define(cmd *command.Command) {
	cmd.Name("deploy:status").Summary("Show services, HTTPS and the last two releases on the deployment host")
	cmd.Description(`Run this in any checkout of the Project.
  forj deploy:status
  forj deploy:status --logs
  forj deploy:status --json

The report combines live Docker state with the host's release history.
Check service health and pending.recovery even when the command succeeds.
An unfinished first deploy returns JSON with live_state "unfinished" and
a nonzero exit code. Check rollback_available before attempting recovery.
Logs can contain private data and cannot be combined with --json.`)
	cmd.Flag(&c.Target).Help("Deployment target in deploy.yaml")
	cmd.Flag(&c.JSON).Help("Print the deployment status as JSON")
	cmd.Flag(&c.Logs).Help("Include the last 20 log lines per container")
}

type deploymentStatus struct {
	Target            string              `json:"target,omitempty"`
	RouteState        string              `json:"route_state,omitempty"`
	LiveRelease       string              `json:"live_release,omitempty"`
	LiveState         string              `json:"live_state"`
	RollbackAvailable bool                `json:"rollback_available"`
	RollbackReason    string              `json:"rollback_reason,omitempty"`
	Listeners         deploymentListeners `json:"listeners,omitempty"`
	liveID            string
	imageMismatch     bool
	canRestoreMissing bool
	rollingBack       bool
	rollbackCheckErr  error
	noHTTP            bool
	routeHint         string
	httpWarnings      []string
	SchemaVersion     int                    `json:"schema_version"`
	Project           string                 `json:"project"`
	Host              string                 `json:"host"`
	Domain            string                 `json:"domain,omitempty"`
	Ingress           string                 `json:"ingress"`
	Upstream          string                 `json:"upstream,omitempty"`
	Tunnel            string                 `json:"tunnel,omitempty"`
	Certificate       *deploymentCertificate `json:"certificate,omitempty"`
	Services          []serviceStatus        `json:"services"`
	Current           releaseStatus          `json:"current"`
	Previous          *releaseStatus         `json:"previous,omitempty"`
	Pending           *pendingStatus         `json:"pending,omitempty"`
}

type deploymentCertificate struct {
	Issuer  string    `json:"issuer"`
	Expires time.Time `json:"expires"`
}

type serviceStatus struct {
	project       string
	build         string
	artifact      string
	portProxy     bool
	RestartCount  *int     `json:"restart_count,omitempty"`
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

// pendingStatus exposes recovery metadata without serializing deployment inputs.
type pendingStatus struct {
	Release   releaseStatus `json:"release"`
	Operation string        `json:"operation"`
	Recovery  string        `json:"recovery"`
}

// pendingSummary keeps text and JSON recovery advice on the inspected target.
func (h *hostDeployment) pendingSummary(rollbackAvailable bool, routeHint string) *pendingStatus {
	p := h.record.Pending
	if p == nil {
		return nil
	}
	if !p.Rollback {
		recovery := h.firstReleaseHint()
		// A withdrawn route can still be draining after an earlier update
		// failed. A new deploy would refuse to replace that App.
		if routeHint != "" {
			recovery = routeHint + " " + h.inspectionHint() + "."
		}
		return &pendingStatus{Release: p.Release.summary(), Operation: "deploy", Recovery: recovery}
	}
	recovery := h.inspectionHint()
	if rollbackAvailable {
		recovery += " before retrying " + deploymentCommand(h.name, "deploy:rollback")
	} else {
		recovery += ". Review the rollback reason before making changes"
	}
	return &pendingStatus{Release: p.Release.summary(), Operation: "rollback", Recovery: recovery}
}

// summary excludes environment fingerprints and the full Compose descriptors from status.
func (r deploymentRelease) summary() releaseStatus {
	if validDockerID(r.ID) {
		return releaseStatus{ID: r.ID[:12], Revision: r.Revision, DeployedAt: r.DeployedAt}
	}
	digest := sha256.Sum256([]byte(r.Manifest))
	return releaseStatus{ID: fmt.Sprintf("%x", digest[:6]), Revision: r.Revision, DeployedAt: r.DeployedAt}
}

// inspectionHint keeps diagnostics on the staged target, even when another one is selected.
func (h *hostDeployment) inspectionHint() string {
	prefix := runtimePrefix(h.name)
	return fmt.Sprintf("Inspect services with %s ps -a and logs with %s logs --tail 30", prefix, prefix)
}

// firstReleaseHint also works before a completed release is available.
func (h *hostDeployment) firstReleaseHint() string {
	return h.inspectionHint() + " before retrying " + deploymentCommand(h.name, "deploy")
}

// Run checks daemon identity before comparing host-owned history with live services.
func (c *StatusCmd) Run(ctx context.Context) error {
	if c.JSON && c.Logs {
		return errors.New("choose --logs or --json")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	ctx, remote, err := openDeployment(ctx, c.Target)
	if err != nil {
		return err
	}
	h := remote.record.History
	if h.Active.Project == "" {
		pending := remote.pendingSummary(false, "")
		if c.JSON {
			status := deploymentStatus{Target: remote.name, SchemaVersion: 1, Project: remote.project, Host: remote.label(),
				LiveState: "unfinished", RollbackReason: "no completed release on this host", Services: []serviceStatus{}, Pending: pending}
			if err := json.NewEncoder(os.Stdout).Encode(status); err != nil {
				return err
			}
		}
		return fmt.Errorf("unfinished first deployment for %s on %s. Pending %s (%s). %s", remote.project, remote.label(), pending.Release.ID, pending.Operation, pending.Recovery)
	}
	target, args, host := remote.pinnedTarget(), remote.engine.args, remote.label()
	status := deploymentStatus{Target: remote.name, SchemaVersion: 1, Project: target.Project, Host: host, Domain: target.Domain, Ingress: target.Ingress, Current: h.Active.summary()}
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
	status.observeRelease(h.Active)
	if status.Domain == "" {
		if err := status.inspectUnboundRoute(ctx, args, h.Active); err != nil {
			return err
		}
	}
	live := h.Active
	if status.liveID != "" && status.liveID == h.Previous.ID && status.liveID != h.Active.ID {
		live = h.Previous
	}
	status.resolveAccess(ctx, target.Host, live)
	if remote.record.pendingMigration() {
		status.RollbackReason = migrationRollbackReason + " The last deployment is unfinished."
	} else if h.migrationsBlockRollback() {
		status.RollbackReason = migrationRecovery(remote.name)
	} else if err := checkManagedMounts(remote.record.Override); err != nil {
		status.RollbackReason = err.Error()
	} else if status.Previous != nil {
		if remote.record.Override == nil && (status.needsRouteRepair() || status.liveID != "" && status.liveID == h.Previous.ID) {
			pending, err := h.Previous.pendingRollback(ctx, args, status.Upstream, status.liveID)
			status.rollbackCheckErr = err
			status.rollingBack = pending.candidate != ""
		}
		mainRoute := status.Domain == "" || strings.HasPrefix(status.Upstream, webAlias(status.Project)+":")
		status.rollingBack = status.rollingBack || mainRoute && remote.record.pendingRollbackRelease(status.Services)
		status.RollbackReason = status.rollbackReason(h, target)
		if status.RollbackReason == "" && h.Active.Inputs != settingsDigest(remote.record.Environment, remote.record.Override, remote.record.Files) {
			status.RollbackReason = "production settings differ from the recorded release"
		}
		if status.RollbackReason == "" {
			if err := remote.checkArtifacts(ctx, h.Previous); err != nil {
				status.RollbackReason = err.Error()
			}
		}
		status.RollbackAvailable = status.RollbackReason == ""
	} else {
		status.RollbackReason = "no previous release on this host"
	}
	status.Pending = remote.pendingSummary(status.RollbackAvailable, status.routeHint)
	if c.JSON {
		return json.NewEncoder(os.Stdout).Encode(status)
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
	} else {
		status.printLogHint(os.Stdout)
	}
	// Preserve the text command's failure signal after printing the available
	// service diagnostics. JSON carries the failed check in rollback_reason.
	return status.rollbackCheckErr
}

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

// needsRouteRepair identifies routes that starting the Compose services alone cannot restore.
func (s deploymentStatus) needsRouteRepair() bool {
	return s.Domain != "" && s.Ingress != "legacy Caddy" && (s.RouteState == "disconnected" || !strings.HasPrefix(s.Upstream, webAlias(s.Project)+":"))
}

// rollbackReason avoids reading saved binaries when the live release already rules out rollback.
func (s deploymentStatus) rollbackReason(h deploymentHistory, target deploymentTarget) string {
	if s.rollbackCheckErr != nil {
		return "could not verify the temporary rollback App. Retry " + deploymentCommand(s.Target, "deploy:status") + " before changing services"
	}
	if s.Domain != target.Domain {
		return "the live HTTPS domain differs from the saved destination"
	}
	if s.needsRouteRepair() && !s.rollingBack {
		return "reconcile the HTTPS route first"
	}
	// The report already gives a recovery command. A rollback error intended
	// for direct invocation would tell the operator to run status again.
	if !s.rollingBack {
		switch s.LiveState {
		case "different":
			return "unavailable for a different live release"
		case "missing":
			return "unavailable without a live release"
		case "incomplete", "mixed":
			return "unavailable until all services match one release"
		case "unverified":
			return "unavailable because the live release could not be verified"
		}
	}
	state := s.LiveState
	if s.liveID != "" {
		state = ""
	}
	if err := h.verifyLiveRollback(s.liveID, state, s.rollingBack, s.Services); err != nil {
		return err.Error()
	}
	if err := h.rollbackEligibility(target); err != nil {
		return err.Error()
	}
	if s.Ingress == "legacy Caddy" {
		if err := h.Previous.checkLegacyRollback(s.Domain, s.Upstream); err != nil {
			return err.Error()
		}
	}
	return ""
}

// print distinguishes observed container state from the host's recorded releases.
func (s deploymentStatus) print(out io.Writer, apps []string) {
	fmt.Fprintf(out, "%s · %s\n", s.Project, s.Host)
	for _, svc := range s.Services {
		state := svc.Status
		if state == "" {
			state = svc.State
		}
		if svc.RestartCount != nil && *svc.RestartCount > 0 {
			state += fmt.Sprintf(" · restarts %d", *svc.RestartCount)
		}
		ports := svc.Ports
		if len(svc.HTTPAddresses) == 1 && !strings.Contains(ports, ",") {
			// The HTTP line below already shows this mapping as a usable URL.
			ports = ""
		}
		fmt.Fprintln(out, strings.TrimRight(fmt.Sprintf("  %-18s %s  %s", svc.Service, state, ports), " "))
	}
	if s.Domain != "" {
		fmt.Fprintf(out, "HTTPS    https://%s/-/ready  %s\n", s.Domain, strings.TrimSpace(s.Ingress+"  "+s.Upstream+"  "+s.RouteState))
		if s.Certificate != nil {
			fmt.Fprintf(out, "TLS      %s · expires %s\n", s.Certificate.Issuer, s.Certificate.Expires.UTC().Format(time.RFC3339))
		} else if s.Ingress == "managed" && !s.needsRouteRepair() && s.routeHint == "" {
			fmt.Fprintf(out, "TLS      certificate unavailable. Run docker logs --tail 50 forj-ingress on the Docker host, then retry %s\n", deploymentCommand(s.Target, "deploy:status"))
		}
	} else if !s.noHTTP && s.Ingress != "loopback" {
		fmt.Fprintln(out, "Ingress ", s.Ingress)
	}
	s.printAccess(out)
	if len(s.Listeners) > 0 {
		fmt.Fprintln(out, "Configured ports")
		s.Listeners.print(out)
		for _, warning := range s.httpWarnings {
			fmt.Fprintln(out, "Warning ", warning)
		}
	}
	if s.LiveState == "current" {
		s.Current.print(out, "Live")
	} else {
		if s.LiveState != "" {
			fmt.Fprintln(out, "Live    ", strings.TrimSpace(s.LiveRelease+"  "+s.LiveState))
		}
		fmt.Fprintln(out, "Release history on the Docker host")
		s.Current.print(out, "Current")
	}
	if s.Previous != nil {
		s.Previous.print(out, "Previous")
	}
	if s.Pending != nil {
		s.Pending.Release.print(out, "Pending")
		fmt.Fprintf(out, "Recovery %s (%s)\n", s.Pending.Recovery, s.Pending.Operation)
	}
	if s.RollbackAvailable && s.rollingBack {
		fmt.Fprintf(out, "Rollback %s  (finish the interrupted rollback)\n", deploymentCommand(s.Target, "deploy:rollback"))
	} else if s.RollbackAvailable {
		fmt.Fprintln(out, "Rollback", deploymentCommand(s.Target, "deploy:rollback"))
	} else if s.RollbackReason != "" {
		fmt.Fprintln(out, "Rollback", s.RollbackReason)
	}
	s.printRecovery(out, apps)
}

// printLogHint points to a restarting service first when logs were not already requested.
func (s deploymentStatus) printLogHint(out io.Writer) {
	for _, svc := range s.Services {
		if svc.State == "restarting" || svc.RestartCount != nil && *svc.RestartCount > 0 {
			fmt.Fprintf(out, "Logs     %s logs -f %s\n", s.runtimePrefix(), svc.Service)
			return
		}
	}
	if slices.ContainsFunc(s.Services, func(svc serviceStatus) bool { return svc.ID != "" }) {
		fmt.Fprintf(out, "Logs     %s --logs\n", deploymentCommand(s.Target, "deploy:status"))
	}
}

// print keeps release IDs aligned when observed containers differ from host history.
func (r releaseStatus) print(out io.Writer, label string) {
	fmt.Fprintln(out, strings.TrimRight(fmt.Sprintf("%-8s %s  %s  %s", label, r.ID, r.DeployedAt, r.Revision), " "))
}

// runtimePrefix makes runtime recovery independent of the operator's active selection.
func (s deploymentStatus) runtimePrefix() string {
	name := s.Target
	if name == "" {
		name = "production"
	}
	return runtimePrefix(name)
}

// printRecovery prioritizes repairing ingress when restarting an App would leave HTTPS unavailable.
func (s deploymentStatus) printRecovery(out io.Writer, apps []string) {
	if s.Pending != nil || s.rollingBack || s.rollbackCheckErr != nil {
		return
	}
	if s.imageMismatch {
		fmt.Fprintf(out, "Repair   %s up  (restore the saved images)\n", s.runtimePrefix())
		return
	}
	if s.canRestoreMissing {
		fmt.Fprintf(out, "Start    %s up  (restore missing services)\n", s.runtimePrefix())
		return
	}
	switch s.LiveState {
	case "different", "incomplete", "mixed", "unverified":
		fmt.Fprintf(out, "Check    %s ps -a\n", s.runtimePrefix())
		fmt.Fprintln(out, "         Wait for any active deployment to finish. Verify which release owns the containers")
		fmt.Fprintf(out, "         and the state volume forj-deploy-state-%s before changing services.\n", s.Project)
		return
	}
	if s.routeHint != "" {
		fmt.Fprintln(out, "HTTPS   ", s.routeHint)
		return
	}
	if s.needsRouteRepair() {
		fmt.Fprintf(out, "Repair   %s  (after any in-progress deployment finishes)\n", deploymentCommand(s.Target, "deploy"))
		return
	}
	for _, app := range apps {
		if !slices.ContainsFunc(s.Services, func(svc serviceStatus) bool {
			return svc.Service == app && svc.State != "missing" && svc.State != "exited" && svc.State != "created"
		}) {
			fmt.Fprintf(out, "Start    %s up\n", s.runtimePrefix())
			return
		}
	}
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

// printAccess uses the readiness route because an API may have no homepage.
func (s deploymentStatus) printAccess(out io.Writer) bool {
	shown := false
	for _, svc := range s.Services {
		if svc.InternalPort != "" {
			fmt.Fprintf(out, "HTTP     %s · internal port %s\n", svc.Service, svc.InternalPort)
			shown = true
		}
		for _, endpoint := range svc.HTTPAddresses {
			fmt.Fprintf(out, "HTTP     %s · http://%s/-/ready (Docker host)\n", svc.Service, endpoint)
			shown = true
		}
	}
	if s.Tunnel != "" {
		fmt.Fprintln(out, "Tunnel  ", s.Tunnel)
	}
	return shown
}

// printRestoredAccess reports new loopback ports without turning a failed
// address lookup into a failed rollback. Retrying could reverse the recovery.
func (r deploymentRelease) printRestoredAccess(ctx context.Context, out io.Writer, host *hostDeployment, services []serviceStatus) {
	if r.Domain != "" {
		fmt.Fprintf(out, "HTTPS    https://%s/-/ready\n", r.Domain)
		return
	}
	if services == nil {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		var err error
		services, err = inspectDeploymentServices(ctx, host.engine.args, r.Project, r.runtimeServices())
		if err != nil {
			fmt.Fprintln(out, "Check current addresses with", deploymentCommand(host.name, "deploy:status"))
			return
		}
	}
	status := deploymentStatus{Ingress: r.Ingress, Services: slices.Clone(services)}
	status.resolveAccess(ctx, host.shared.Host, r)
	if !status.printAccess(out) && !status.noHTTP {
		fmt.Fprintln(out, "Check current addresses with", deploymentCommand(host.name, "deploy:status"))
	}
}
