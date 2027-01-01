package deploy

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"goforj.dev/internal/compose"
)

// printLogs confines private container logs to an explicit text-mode request.
func (s deploymentStatus) printLogs(ctx context.Context, args []string, out, diagnostics io.Writer) error {
	for _, svc := range s.Services {
		if svc.ID == "" {
			continue
		}
		fmt.Fprintf(out, "\n%s logs · %s\n", svc.Service, svc.ID)
		cmd := compose.Docker(ctx, args, "logs", "--tail", "20", svc.ID)
		cmd.Stdout, cmd.Stderr = out, diagnostics
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("logs for %s: %w", svc.Service, err)
		}
	}
	return nil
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
