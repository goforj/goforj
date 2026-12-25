package forj

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"

	"goforj.dev/command"
	"goforj.dev/project"
)

const portProxyService = "forj-ports"
const portProxyLabel = "dev.goforj.ports"

// deploymentListeners uses the native ingress wire format, for example tcp:9000 maps to app:7000.
type deploymentListeners map[string]string

// deploymentPublishFlag keeps the portable bundle and the managed deployment on the same syntax.
func deploymentPublishFlag(cmd *command.Command, publish *[]string) {
	cmd.Flag(publish).Separator(',').Help("Publish HOST[:[APP:]PORT][/tcp|udp] through GoForj Ingress. Repeat for more ports or use none to clear the set")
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

// print describes the requested public exposure separately from private HTTP addresses.
func (l deploymentListeners) print(w io.Writer) {
	for _, key := range slices.Sorted(maps.Keys(l)) {
		proto, port, _ := strings.Cut(key, ":")
		fmt.Fprintf(w, "  %-10s %s -> %s via GoForj Ingress\n", strings.ToUpper(proto), port, l[key])
	}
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

// portProxyIDs excludes unrelated services and containers started by other Projects on this daemon.
func portProxyIDs(ctx context.Context, args []string, projectName string) (string, error) {
	return proxyDocker(ctx, args, "ps", "-aq", "--no-trunc",
		"--filter", "label=com.docker.compose.project="+projectName,
		"--filter", "label=com.docker.compose.service="+portProxyService,
		"--filter", "label="+portProxyLabel+"="+projectName)
}

// checkSavedPorts catches listeners published by another checkout, even when this one has private history.
func checkSavedPorts(ctx context.Context, args []string, projectName string) error {
	ids, err := portProxyIDs(ctx, args, projectName)
	if err != nil {
		return err
	}
	if ids != "" {
		return fmt.Errorf("%s already publishes ports. Supply the complete --publish set or --publish none to remove it. In GitHub Actions, set FORJ_PUBLISH", projectName)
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
