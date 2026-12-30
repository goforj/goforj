package deploy

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"

	"goforj.dev/internal/compose"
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
