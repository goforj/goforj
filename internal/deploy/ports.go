package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"goforj.dev/command"
	"goforj.dev/project"
	"gopkg.in/yaml.v3"
)

const portProxyService = "forj-ports"
const portProxyLabel = "dev.goforj.ports"
const deploymentParent = "_FORJ_DEPLOY_PARENT"

// deploymentListeners uses the native ingress wire format, for example tcp:9000 maps to app:7000.
type deploymentListeners map[string]string

// deploymentPublishFlag keeps the portable bundle and the managed deployment on the same syntax.
func deploymentPublishFlag(cmd *command.Command, publish *[]string) {
	cmd.Flag(publish).Separator(',').Help("Forward raw TCP or UDP on all IPv4 interfaces, e.g. 9000:7000 or 9000:game:7000/udp. Repeat for more ports or use none to clear the set")
}

// deploymentPort requires the same canonical decimal notation as the ingress listener parser.
func deploymentPort(raw string) bool {
	n, err := strconv.ParseUint(raw, 10, 16)
	return err == nil && n > 0 && strconv.FormatUint(n, 10) == raw
}

// parseDeploymentListeners accepts Docker-style port pairs and limits the upstream to a Project App.
func parseDeploymentListeners(specs []string, apps []string) (deploymentListeners, error) {
	if len(specs) == 0 || slices.Equal(specs, []string{"none"}) {
		return nil, nil
	}
	listeners := make(deploymentListeners, len(specs))
	for _, spec := range specs {
		address, proto, found := strings.Cut(spec, "/")
		if !found {
			proto = "tcp"
		}
		host, target, pair := strings.Cut(address, ":")
		if !pair {
			target = host
		}
		app, port, named := strings.Cut(target, ":")
		if !named {
			app, port = project.DefaultAppName, target
		}
		if !deploymentPort(host) || !deploymentPort(port) || (proto != "tcp" && proto != "udp") {
			return nil, fmt.Errorf("invalid --publish %q. Use 9000:7000/tcp or 9000:game:7000/udp, or specify none by itself", spec)
		}
		if proto == "tcp" && (host == "80" || host == "443" || host == "18081") {
			return nil, fmt.Errorf("TCP port %s is reserved for ingress. Choose a different host port", host)
		}
		if !slices.Contains(apps, app) || !project.IsSafeAppName(app) || len(app) > 128 || app == "localhost" {
			return nil, fmt.Errorf("invalid --publish App %q. Choose a routable Project App from %s", app, strings.Join(apps, ", "))
		}
		key := proto + ":" + host
		if _, exists := listeners[key]; exists {
			return nil, fmt.Errorf("duplicate --publish listener %s. Specify each host port once per protocol", key)
		}
		listeners[key] = app + ":" + port
	}
	return listeners, nil
}

// spec stores a stable set so changing flag order does not invalidate an otherwise safe rollback.
func (l deploymentListeners) spec() string {
	var specs []string
	for _, key := range slices.Sorted(maps.Keys(l)) {
		proto, port, _ := strings.Cut(key, ":")
		specs = append(specs, port+":"+l[key]+"/"+proto)
	}
	return strings.Join(specs, ",")
}

// httpWarning catches raw TCP mappings that bypass HTTPS even when the App has a domain.
func (l deploymentListeners) httpWarning(app, port string) string {
	var ports []string
	upstream := app + ":" + port
	for key, target := range l {
		if host, tcp := strings.CutPrefix(key, "tcp:"); tcp && target == upstream {
			ports = append(ports, host)
		}
	}
	if len(ports) == 0 {
		return ""
	}
	slices.Sort(ports)
	return fmt.Sprintf("Public HTTP on TCP %s reaches %s without TLS.", strings.Join(ports, ", "), upstream)
}

// print describes the requested public exposure separately from private HTTP addresses.
func (l deploymentListeners) print(w io.Writer) {
	for _, key := range slices.Sorted(maps.Keys(l)) {
		proto, port, _ := strings.Cut(key, ":")
		fmt.Fprintf(w, "  %-10s %s -> %s via GoForj Ingress\n", strings.ToUpper(proto), port, l[key])
	}
}

// configurePorts catches a dangling override before a withdrawal can stage a
// release whose generated Compose file no longer defines the port proxy.
func (p deploymentPlan) configurePorts(specs []string) error {
	if p.override && slices.Equal(specs, []string{"none"}) {
		raw, err := os.ReadFile(filepath.Join(p.work.directory(), "compose.override.yaml"))
		if err != nil {
			return err
		}
		var override struct {
			Services map[string]yaml.Node
		}
		if err := yaml.Unmarshal(raw, &override); err != nil {
			return fmt.Errorf("read compose.override.yaml: %w", err)
		}
		if _, found := override.Services[portProxyService]; found {
			return fmt.Errorf("remove %s from deploy/%s/compose.override.yaml before using --publish none. To clear the entire saved override, deploy an empty file at that path", portProxyService, p.targetName)
		}
	}
	return p.publishPorts(specs)
}

// publishPorts gives each Project its own bindings so adding a port never recreates the host's HTTPS proxy.
func (s *deploymentStack) publishPorts(specs []string) error {
	listeners, err := parseDeploymentListeners(specs, slices.Sorted(maps.Keys(s.Apps)))
	if err != nil || len(listeners) == 0 {
		return err
	}
	if _, taken := s.Services[portProxyService]; taken {
		return fmt.Errorf("service %s is reserved when using --publish", portProxyService)
	}
	if len(s.Name) > 128 {
		return fmt.Errorf("deployment name %q exceeds the 128-character limit for GoForj Ingress", s.Name)
	}
	// Check routability on publication so status can still show older mappings.
	for _, address := range listeners {
		if app, _, _ := strings.Cut(address, ":"); len(app) > 63 {
			return fmt.Errorf("--publish App %q exceeds the 63-character DNS label limit. Choose a Project App with a shorter name", app)
		}
	}
	s.Listeners = listeners
	if s.Networks == nil {
		s.Networks = map[string]any{"default": map[string]any{}}
	}
	s.Networks["ports"] = map[string]any{"labels": map[string]string{portProxyLabel: s.Name}}
	dependencies := make(map[string]map[string]string)
	var ports []string
	for _, key := range slices.Sorted(maps.Keys(listeners)) {
		proto, port, _ := strings.Cut(key, ":")
		ports = append(ports, "0.0.0.0:"+port+":"+port+"/"+proto)
		app, _, _ := strings.Cut(listeners[key], ":")
		service := s.Services[app]
		networks, ok := service["networks"].(map[string]any)
		if !ok {
			networks = map[string]any{"default": map[string]any{}}
			service["networks"] = networks
		}
		networks["ports"] = map[string]any{}
		condition := "service_started"
		if service["healthcheck"] != nil {
			condition = "service_healthy"
		}
		dependencies[app] = map[string]string{"condition": condition}
	}
	raw, err := json.Marshal(listeners)
	if err != nil {
		return err
	}
	s.Services[portProxyService] = map[string]any{
		"command":           []string{"serve", "--project", s.Name, "--listeners", string(raw)},
		"ports":             ports,
		"networks":          []string{"ports"},
		"depends_on":        dependencies,
		"labels":            map[string]string{portProxyLabel: s.Name},
		"restart":           "unless-stopped",
		"read_only":         true,
		"cap_drop":          []string{"ALL"},
		"security_opt":      []string{"no-new-privileges:true"},
		"stop_grace_period": "35s",
	}
	return nil
}

// checkPortConflicts catches existing Docker publications before Compose can replace a healthy App.
// Docker still arbitrates concurrent binds and ports held by processes outside Docker.
func checkPortConflicts(ctx context.Context, args []string, projectName string, addresses []string) error {
	if len(addresses) == 0 {
		return nil
	}
	query := []string{"ps", "--no-trunc", "--format", `{{.ID}}|{{.Label "dev.goforj.ports"}}|{{.Label "com.docker.compose.project"}}|{{.Label "com.docker.compose.service"}}`}
	for _, address := range addresses {
		proto, port, _ := strings.Cut(address, ":")
		query = append(query, "--filter", "publish="+port+"/"+proto)
	}
	rows, err := proxyDocker(ctx, args, query...)
	if err != nil {
		return err
	}
	for row := range strings.Lines(rows) {
		id, owner, _ := strings.Cut(strings.TrimSpace(row), "|")
		if projectName != "" && owner == projectName+"|"+projectName+"|"+portProxyService {
			continue
		}
		if !validDockerID(id) {
			return fmt.Errorf("cannot identify the Docker container publishing the requested ports")
		}
		raw, err := proxyDocker(ctx, args, "container", "inspect", "--format", `{{json .NetworkSettings.Ports}}`, "--", id)
		if err != nil {
			return err
		}
		conflict, err := conflictingHostPort(raw, addresses, projectName != "")
		if err != nil {
			return err
		}
		if conflict != "" {
			action := "Choose another host port with --publish"
			if projectName == "" {
				action = "Managed HTTPS needs ports 80 and 443. To keep your own proxy, use --ingress external without --domain"
			}
			return fmt.Errorf("%s is already published by Docker container %.12s. %s", conflict, id, action)
		}
	}
	return nil
}

// conflictingHostPort accounts for the Project's explicit IPv4 bindings and the shared proxy's dual-stack bindings.
func conflictingHostPort(raw string, addresses []string, ipv4Only bool) (string, error) {
	var ports map[string][]struct{ HostIP, HostPort string }
	if err := json.Unmarshal([]byte(raw), &ports); err != nil {
		return "", fmt.Errorf("read published Docker ports: %w", err)
	}
	for _, target := range slices.Sorted(maps.Keys(ports)) {
		_, proto, _ := strings.Cut(target, "/")
		for _, binding := range ports[target] {
			if ip := net.ParseIP(binding.HostIP); ipv4Only && ip != nil && ip.To4() == nil {
				continue
			}
			if slices.Contains(addresses, proto+":"+binding.HostPort) {
				return strings.ToUpper(proto) + " port " + binding.HostPort, nil
			}
		}
	}
	return "", nil
}

// portProxyIDs excludes unrelated services and containers started by other Projects on this daemon.
func portProxyIDs(ctx context.Context, args []string, projectName string) (string, error) {
	return proxyDocker(ctx, args, "ps", "-aq", "--no-trunc",
		"--filter", "label=com.docker.compose.project="+projectName,
		"--filter", "label=com.docker.compose.service="+portProxyService,
		"--filter", "label="+portProxyLabel+"="+projectName)
}

// checkSavedPorts catches listeners published by another checkout, even when this one has private history.
func checkSavedPorts(ctx context.Context, args []string, projectName, target string) error {
	ids, err := portProxyIDs(ctx, args, projectName)
	if err != nil {
		return err
	}
	if ids != "" {
		return fmt.Errorf("%s already publishes ports. Run %s from the Project root with the complete --publish set or --publish none to remove it. In GitHub Actions, set FORJ_PUBLISH", projectName, deploymentCommand(target, "deploy"))
	}
	return nil
}

// checkBundlePorts prevents a private bundle from leaving an earlier proxy bound to the host.
func checkBundlePorts(ctx context.Context, projectName string, data []byte, withdraw bool) error {
	if bytes.Contains(data, []byte(portProxyLabel+":")) {
		if withdraw {
			return errors.New("this bundle still publishes ports. Run forj deploy:render without port mappings and transfer the new bundle first")
		}
		return nil
	}
	if withdraw {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	ids, err := portProxyIDs(ctx, nil, projectName)
	if err != nil {
		return err
	}
	if ids != "" {
		return fmt.Errorf("%s already publishes ports. Run forj deploy --publish none in this bundle to close them, or use a bundle with the intended mappings", projectName)
	}
	return nil
}

// startBundle checks the live stack under the same host lock as source deploys.
func (d selectedDeployment) startBundle(ctx context.Context, activate func() error) (runErr error) {
	if !d.withdrawPorts && os.Getenv(deploymentParent) == strconv.Itoa(os.Getppid()) {
		// The source controller already holds the lock through this child process.
		return activate()
	}
	unlock, err := lockDeploymentHost(ctx, nil, d.Project, lockBundle)
	if err != nil {
		return err
	}
	defer func() { runErr = errors.Join(runErr, unlock()) }()
	raw, err := os.ReadFile(d.Files[0])
	if err != nil {
		return err
	}
	if err := checkBundlePorts(ctx, d.Project, raw, d.withdrawPorts); err != nil {
		return err
	}
	if err := checkPrivateRoute(ctx, nil, d.Project, ""); err != nil {
		return err
	}
	services, err := inspectForMutation(ctx, nil, d.Binding)
	if err != nil {
		return err
	}
	var planned []string
	for _, app := range d.Apps {
		planned = append(planned, app.Service)
	}
	if err := checkRetiredApps(services, planned, nil); err != nil {
		return err
	}
	if d.args[0] == "up" {
		// Only deploy deliberately replaces a different release and runs migrations.
		if err := checkServiceBuilds(raw, services); err != nil {
			return err
		}
	}
	if d.EnvFile != "" {
		if err := checkBundleVolumes(ctx, nil, d.Project, ".", string(raw)); err != nil {
			return err
		}
	}
	if err := activate(); err != nil || !d.withdrawPorts {
		return err
	}
	if err := removePortProxy(ctx, nil, d.Project); err != nil {
		return fmt.Errorf("check the published ports and retry forj deploy --publish none: %w", err)
	}
	return nil
}

// removePortProxy withdraws this Project's transport service and network without removing unrelated Compose orphans.
func removePortProxy(ctx context.Context, args []string, projectName string) error {
	ids, err := portProxyIDs(ctx, args, projectName)
	if err != nil {
		return err
	}
	for _, id := range strings.Fields(ids) {
		if _, err := proxyDocker(ctx, args, "stop", id); err != nil {
			return err
		}
		if _, err := proxyDocker(ctx, args, "rm", id); err != nil {
			return err
		}
	}
	networks, err := proxyDocker(ctx, args, "network", "ls", "-q", "--no-trunc",
		"--filter", "label=com.docker.compose.project="+projectName,
		"--filter", "label=com.docker.compose.network=ports",
		"--filter", "label="+portProxyLabel+"="+projectName)
	if err != nil {
		return err
	}
	for _, network := range strings.Fields(networks) {
		if _, err := proxyDocker(ctx, args, "network", "rm", network); err != nil {
			return err
		}
	}
	return nil
}
