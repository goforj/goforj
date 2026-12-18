package install

import (
	"fmt"
	"os"

	"goforj.dev/internal/atlas/agents"
)

// manageRouter keeps user-wide launchers independent of the working directory and Project files.
func (r *discoveryRun) manageRouter(agent agents.Agent, action discoveryAction, dry bool) error {
	path, err := agent.RouterPath()
	if err != nil {
		return err
	}
	data, mode, err := readInstructionFile(path, 0600)
	if err != nil {
		return err
	}
	next, present, err := agent.RouterConfig(data, action != discoveryRemove)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if action == discoveryCheck || action == discoveryUpdate || present == (action == discoveryInstall) {
		state := "absent"
		if present {
			state = "current"
		}
		fmt.Fprintf(r.out, "%s Atlas router: %s (%s)\n", agent.DisplayName(), state, path)
		return nil
	}
	if dry {
		fmt.Fprintf(r.out, "Would %s %s Atlas router in %s\n", action, agent.DisplayName(), path)
		return nil
	}
	if len(next) == 0 {
		err = os.Remove(path)
	} else {
		err = writeDiscovery(path, next, mode)
	}
	if err == nil {
		r.changed = true
		fmt.Fprintf(r.out, "Updated %s Atlas router configuration in %s. Start a new session.\n", agent.DisplayName(), path)
	}
	return err
}
