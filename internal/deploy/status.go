package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"goforj.dev/command"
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
	hint := h.inspectionHint() + " before retrying " + deploymentCommand(h.name, "deploy")
	if h.record.History.Active.Project == "" && h.record.Pending != nil {
		hint += ". To correct the pending settings, run " + deploymentCommand(h.name, "deploy:settings") + " --out DIR"
	}
	return hint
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
	if remote.record.History.Active.Project == "" {
		return c.unfinished(remote)
	}
	status, err := remote.currentStatus(ctx)
	if err != nil {
		return err
	}
	if c.JSON {
		return json.NewEncoder(os.Stdout).Encode(status)
	}
	status.print(os.Stdout, remote.record.History.Active.runtimeServices())
	if c.Logs {
		if err := status.printLogs(ctx, remote.engine.args, os.Stdout, os.Stderr); err != nil {
			return err
		}
	} else {
		status.printLogHint(os.Stdout)
	}
	// JSON carries a failed rollback check in rollback_reason. Preserve the
	// text command's failure signal after printing the service diagnostics.
	return status.rollbackCheckErr
}

// unfinished still provides a machine-readable recovery plan when no
// deployment has completed. Both output modes return a failing exit code.
func (c *StatusCmd) unfinished(remote *hostDeployment) error {
	pending := remote.pendingSummary(false, "")
	if c.JSON {
		status := deploymentStatus{
			SchemaVersion:  1,
			Target:         remote.name,
			Project:        remote.project,
			Host:           remote.label(),
			LiveState:      "unfinished",
			RollbackReason: "no completed release on this host",
			Services:       []serviceStatus{},
			Pending:        pending,
		}
		if err := json.NewEncoder(os.Stdout).Encode(status); err != nil {
			return err
		}
	}
	return fmt.Errorf("unfinished first deployment for %s on %s. Pending %s (%s). %s", remote.project, remote.label(), pending.Release.ID, pending.Operation, pending.Recovery)
}

// currentStatus reconciles the saved releases with one live observation so
// text and JSON report the same routes, access instructions and recovery plan.
func (h *hostDeployment) currentStatus(ctx context.Context) (deploymentStatus, error) {
	history, args := h.record.History, h.engine.args
	target := h.pinnedTarget()
	status := deploymentStatus{
		SchemaVersion: 1,
		Target:        h.name,
		Project:       target.Project,
		Host:          h.label(),
		Domain:        target.Domain,
		Ingress:       target.Ingress,
		Current:       history.Active.summary(),
	}
	if history.Active.Publish != "" {
		var err error
		status.Listeners, err = parseDeploymentListeners(strings.Split(history.Active.Publish, ","), history.Active.Apps)
		if err != nil {
			return deploymentStatus{}, fmt.Errorf("read saved ports: %w", err)
		}
	}
	if status.Ingress == "" {
		status.Ingress = "loopback"
	}
	if history.Previous.Project == target.Project && history.Previous.Daemon == history.Active.Daemon {
		prior := history.Previous.summary()
		status.Previous = &prior
	}
	if err := status.inspect(ctx, args, history.Active.runtimeServices()); err != nil {
		return deploymentStatus{}, err
	}
	status.observeRelease(history.Active)
	if status.Domain == "" {
		if err := status.inspectUnboundRoute(ctx, args, history.Active); err != nil {
			return deploymentStatus{}, err
		}
	}
	live := history.Active
	if status.liveID != "" && status.liveID == history.Previous.ID && status.liveID != history.Active.ID {
		live = history.Previous
	}
	status.resolveAccess(ctx, target.Host, live)
	status.RollbackReason = status.assessRollback(ctx, h, target)
	status.RollbackAvailable = status.RollbackReason == ""
	status.Pending = h.pendingSummary(status.RollbackAvailable, status.routeHint)
	return status, nil
}

// assessRollback checks the cheapest blockers first. Inspect recovery images
// only when the live revision and the saved inputs permit a rollback.
func (s *deploymentStatus) assessRollback(ctx context.Context, remote *hostDeployment, target deploymentTarget) string {
	record := &remote.record
	h := record.History
	if record.pendingMigration() {
		return migrationRollbackReason + " The last deployment is unfinished."
	}
	if h.migrationsBlockRollback() {
		return migrationRecovery(remote.name)
	}
	if err := checkManagedMounts(record.Override); err != nil {
		return err.Error()
	}
	if s.Previous == nil {
		return "no previous release on this host"
	}
	if record.Override == nil && (s.needsRouteRepair() || s.liveID != "" && s.liveID == h.Previous.ID) {
		pending, err := h.Previous.pendingRollback(ctx, remote.engine.args, s.Upstream, s.liveID)
		s.rollbackCheckErr = err
		s.rollingBack = pending.candidate != ""
	}
	mainRoute := s.Domain == "" || strings.HasPrefix(s.Upstream, webAlias(s.Project)+":")
	s.rollingBack = s.rollingBack || mainRoute && record.pendingRollbackRelease(s.Services)
	if reason := s.rollbackReason(h, target); reason != "" {
		return reason
	}
	if h.Active.Inputs != settingsDigest(record.Environment, record.Override, record.Files) {
		return "production settings differ from the recorded release"
	}
	if err := remote.checkArtifacts(ctx, h.Previous); err != nil {
		return err.Error()
	}
	return ""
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
