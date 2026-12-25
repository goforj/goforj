package forj

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"goforj.dev/command"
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
	cmd.Flag(&c.JSON).Help("Print the deployment status as JSON")
	cmd.Flag(&c.Logs).Help("Include the last 20 log lines per container")
}

type deploymentStatus struct {
	SchemaVersion int                    `json:"schema_version"`
	Project       string                 `json:"project"`
	Host          string                 `json:"host"`
	Domain        string                 `json:"domain,omitempty"`
	Ingress       string                 `json:"ingress"`
	Upstream      string                 `json:"upstream,omitempty"`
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
	ID      string `json:"id,omitempty"`
	Service string `json:"service"`
	State   string `json:"state"`
	Status  string `json:"status,omitempty"`
	Health  string `json:"health,omitempty"`
	Ports   string `json:"ports,omitempty"`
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
	host := target.Host
	if host == "" {
		host = "active Docker context"
	}
	run := func(a ...string) (string, error) { return proxyDocker(ctx, args, a...) }
	status := deploymentStatus{SchemaVersion: 1, Project: target.Project, Host: host, Domain: target.Domain, Ingress: target.Ingress, Current: h.Active.summary()}
	if status.Ingress == "" {
		status.Ingress = "loopback"
	}
	if h.Previous.Project == target.Project && h.Previous.Daemon == h.Active.Daemon {
		prior := h.Previous.summary()
		status.Previous = &prior
	}
	raw, err := run("ps", "-a", "--filter", "label=com.docker.compose.project="+target.Project, "--format", `{"id":{{json .ID}},"service":{{json (.Label "com.docker.compose.service")}},"state":{{json .State}},"status":{{json .Status}},"ports":{{json .Ports}},"oneoff":{{json (.Label "com.docker.compose.oneoff")}}}`)
	if err != nil {
		return err
	}
	if status.Services, err = deploymentServices(raw, h.Active.Apps); err != nil {
		return err
	}
	if target.Domain != "" {
		status.Ingress = "unavailable"
		stack := deploymentStack{Name: target.Project, Domain: target.Domain}
		if upstream, err := stack.activeUpstream(ctx, args); err == nil && upstream != "" {
			status.Ingress = "managed"
			status.Upstream = upstream
			raw, err := run("exec", proxyContainer, "ingress", "status", "--domain", target.Domain)
			if err == nil {
				var cert deploymentCertificate
				if err := json.Unmarshal([]byte(raw), &cert); err != nil {
					return fmt.Errorf("read ingress certificate: %w", err)
				}
				status.Certificate = &cert
			}
		} else if hasLegacyProxy(ctx, args) {
			status.Ingress = "legacy Caddy"
		}
	}
	if c.JSON {
		return json.NewEncoder(os.Stdout).Encode(status)
	}
	status.print(os.Stdout)
	status.printAccess(os.Stdout, target.Host, h.Active)
	if c.Logs {
		for _, svc := range status.Services {
			if svc.ID == "" {
				continue
			}
			fmt.Printf("\n%s logs · %s\n", svc.Service, svc.ID)
			cmd := exec.CommandContext(ctx, "docker", append(args, "logs", "--tail", "20", svc.ID)...)
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("logs for %s: %w", svc.Service, err)
			}
		}
	}
	return nil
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

// print distinguishes observed container state from checkout-local release records.
func (s deploymentStatus) print(out io.Writer) {
	fmt.Fprintf(out, "%s · production · %s\n", s.Project, s.Host)
	for _, svc := range s.Services {
		state := svc.Status
		if state == "" {
			state = svc.State
		}
		fmt.Fprintln(out, strings.TrimRight(fmt.Sprintf("  %-18s %s  %s", svc.Service, state, svc.Ports), " "))
	}
	if s.Domain == "" {
		fmt.Fprintln(out, "Ingress", s.Ingress)
	} else {
		fmt.Fprintf(out, "HTTPS    https://%s  %s  %s\n", s.Domain, s.Ingress, s.Upstream)
		if s.Certificate != nil {
			fmt.Fprintf(out, "TLS      %s · expires %s\n", s.Certificate.Issuer, s.Certificate.Expires.UTC().Format(time.RFC3339))
		} else {
			fmt.Fprintln(out, "TLS      certificate unavailable")
		}
	}
	fmt.Fprintln(out, "Release history in this checkout")
	for i, r := range []*releaseStatus{&s.Current, s.Previous} {
		if r != nil {
			fmt.Fprintln(out, strings.TrimRight(fmt.Sprintf("  %-9s %s  %s  %s", []string{"Current", "Previous"}[i], r.ID, r.DeployedAt, r.Revision), " "))
		}
	}
	fmt.Fprintln(out, "Logs     forj deploy:status --logs")
}

// printAccess pairs live loopback mappings with the last release's HTTP ports.
// Missing or older manifests still allow service inspection without guessing a URL.
func (s deploymentStatus) printAccess(out io.Writer, host string, release deploymentRelease) {
	var manifest struct {
		Services map[string]struct {
			Environment map[string]string
		}
	}
	if s.Ingress == "external" || yaml.Unmarshal([]byte(release.Manifest), &manifest) != nil {
		return
	}
	var forwards []string
	for _, svc := range s.Services {
		if svc.State != "running" || !slices.Contains(release.Apps, svc.Service) {
			continue
		}
		port := manifest.Services[svc.Service].Environment["API_HTTP_PORT"]
		if port == "" {
			continue
		}
		for mapping := range strings.SplitSeq(svc.Ports, ",") {
			endpoint, target, ok := strings.Cut(strings.TrimSpace(mapping), "->")
			if ok && target == port+"/tcp" && deploymentLoopback(endpoint) {
				fmt.Fprintf(out, "HTTP     %s · http://%s (Docker host)\n", svc.Service, endpoint)
				forwards = append(forwards, endpoint)
			}
		}
	}
	if tunnel := deploymentTunnel(host, forwards); tunnel != "" {
		fmt.Fprintln(out, "Tunnel  ", tunnel)
	}
}
