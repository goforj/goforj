package deploy

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"goforj.dev/internal/compose"
	"goforj.dev/internal/provision"
	"goforj.dev/project"
)

// addresses shares one Compose snapshot between published ports and the managed network check.
func (s deploymentStack) addresses(ctx context.Context, args []string) (map[string]string, []string, error) {
	if len(s.HTTPApps) == 0 || s.Ingress == "external" {
		return nil, nil, nil
	}
	cmd := compose.Docker(ctx, args, "compose", "--project-name", s.Name, "ps", "--format", "json")
	cmd.Dir = s.work.directory()
	if s.work != nil {
		manifest, err := os.ReadFile(filepath.Join(s.work.dir, "compose.yaml"))
		if err != nil {
			return nil, nil, err
		}
		inputs, err := compose.ReleaseInputs(manifest, filepath.Join(s.work.dir, ".env"), len(args) > 0)
		if err != nil {
			return nil, nil, err
		}
		cmd.Env = inputs.Env
	} else if len(s.Migrations) > 0 {
		env, err := compose.FileEnvironment(filepath.Join(s.work.directory(), "compose.yaml"), filepath.Join(s.work.directory(), ".env"), len(args) > 0)
		if err != nil {
			return nil, nil, err
		}
		cmd.Env = env
	}
	output, err := cmd.Output()
	if err != nil {
		return nil, nil, fmt.Errorf("list published ports: %w", err)
	}
	rows, err := compose.Containers(output)
	if err != nil {
		return nil, nil, fmt.Errorf("read published ports: %w", err)
	}
	addresses := make(map[string]string)
	var web []string
	for _, row := range rows {
		if row.Project != s.Name || row.State != "running" {
			continue
		}
		if row.Service == project.DefaultAppName && row.ID != "" {
			web = append(web, row.ID)
		}
		service, ok := s.Services[row.Service]
		if !ok || addresses[row.Service] != "" {
			continue
		}
		env, _ := service["environment"].(map[string]string)
		for _, port := range row.Publishers {
			if port.Protocol == "tcp" && port.PublishedPort != 0 && strconv.Itoa(int(port.TargetPort)) == env["API_HTTP_PORT"] {
				addresses[row.Service] = net.JoinHostPort(port.URL, strconv.Itoa(int(port.PublishedPort)))
				break
			}
		}
	}
	return addresses, web, nil
}

// deploymentLoopback limits suggested forwarding commands to published host-local TCP ports.
func deploymentLoopback(endpoint string) bool {
	addr, port, err := net.SplitHostPort(endpoint)
	n, parseErr := strconv.ParseUint(port, 10, 16)
	return err == nil && addr == "127.0.0.1" && parseErr == nil && n > 0
}

// deploymentTunnel forwards private HTTP ports on a validated SSH target without exposing public listeners.
func deploymentTunnel(ctx context.Context, host string, endpoints []string) string {
	args := []string{"ssh", "-N"}
	for _, endpoint := range endpoints {
		if !deploymentLoopback(endpoint) {
			continue
		}
		args = append(args, "-L", endpoint+":"+endpoint)
	}
	if len(args) == 2 {
		return ""
	}
	if host == "" {
		host = dockerSSHHost(ctx)
		if host == "" {
			return ""
		}
	}
	// Without this option ssh can stay connected after a local port conflict.
	args = append(args, "-o", "ExitOnForwardFailure=yes")
	name, port, custom := strings.Cut(host, ":")
	if custom {
		args = append(args, "-p", port)
	}
	return strings.Join(append(args, name), " ")
}

// dockerSSHHost resolves the transport only when a private HTTP port needs
// forwarding. A missing local context must never turn a healthy deploy into
// an error. Only a validated SSH destination may enter the suggested command.
func dockerSSHHost(ctx context.Context) string {
	name := compose.DockerContext(ctx)
	if name == "" {
		name = os.Getenv("DOCKER_CONTEXT")
	}
	endpoint := os.Getenv("DOCKER_HOST")
	if name != "" {
		if name == "default" || !deploymentContextName.MatchString(name) {
			return ""
		}
		probe, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		raw, err := compose.Docker(probe, nil, "context", "inspect", name, "--format", "{{.Endpoints.docker.Host}}").Output()
		if err != nil {
			return ""
		}
		endpoint = strings.TrimSpace(string(raw))
	}
	authority, ok := strings.CutPrefix(endpoint, "ssh://")
	if !ok {
		return ""
	}
	host, _, _ := strings.Cut(authority, "/")
	if _, err := provision.SSHArgs(host); err != nil {
		return ""
	}
	return host
}
