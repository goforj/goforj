package forj

import (
	"context"
	"fmt"
	"net"
	"os/exec"
	"strconv"

	"goforj.dev/internal/compose"
)

// addresses resolves all published HTTP ports in one request, including on remote Docker hosts.
func (s deploymentStack) addresses(ctx context.Context, args []string) (map[string]string, error) {
	if len(s.HTTPApps) == 0 || s.Ingress == "external" {
		return nil, nil
	}
	cmd := exec.CommandContext(ctx, "docker", append(args, "compose", "--project-name", s.Name, "ps", "--format", "json")...)
	cmd.Dir = deploymentDir
	cmd.Env = compose.Environment(len(args) > 0)
	output, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("list published ports: %w", err)
	}
	rows, err := compose.Containers(output)
	if err != nil {
		return nil, fmt.Errorf("read published ports: %w", err)
	}
	addresses := make(map[string]string)
	for _, row := range rows {
		if row.Project != s.Name || row.State != "running" || addresses[row.Service] != "" {
			continue
		}
		service, ok := s.Services[row.Service]
		if !ok {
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
	return addresses, nil
}
