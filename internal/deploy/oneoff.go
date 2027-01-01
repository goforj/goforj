package deploy

import (
	"fmt"
	"slices"
	"strings"

	"goforj.dev/internal/deploy/targets"
)

// OneOffRelease routes "use NAME deploy:status" through the same native command
// as "deploy:status --target NAME". A nil result leaves runtime and App arguments
// untouched, including App selectors and operator-owned Compose bindings.
func OneOffRelease(args []string) ([]string, error) {
	args = runtimeArgs(args)
	if len(args) < 3 || args[0] != "use" {
		return nil, nil
	}
	name, tail := args[1], runtimeArgs(args[2:])
	unattended := len(tail) != 0 && tail[0] == "--no-interaction"
	if unattended {
		tail = tail[1:]
	}
	help := len(tail) != 0 && tail[0] == "help"
	if help {
		tail = tail[1:]
	}
	if len(tail) == 0 || !slices.Contains(releaseCommands, tail[0]) {
		return nil, nil
	}
	cfg, err := targets.Load()
	if err != nil {
		return nil, err
	}
	if _, managed := cfg.Targets[name]; !managed {
		return nil, nil
	}
	for _, arg := range tail[1:] {
		flag, _, _ := strings.Cut(arg, "=")
		if flag == "--target" || flag == "-target" {
			return nil, fmt.Errorf("forj use %s already selects the target. Remove %s", name, flag)
		}
	}
	cmd := []string{tail[0], "--target", name}
	if help {
		cmd = append(cmd, "--help")
	} else if unattended && (tail[0] == "deploy" || tail[0] == "deploy:rollback" || tail[0] == "deploy:unroute") {
		cmd = append(cmd, "--no-interaction")
	}
	return append(cmd, tail[1:]...), nil
}
