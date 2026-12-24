package forj

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"goforj.dev/command"
	"goforj.dev/console"
	"goforj.dev/internal/provision"
	"gopkg.in/yaml.v3"
)

// DeployUnrouteCmd withdraws public access without stopping a Project or deleting its data.
type DeployUnrouteCmd struct{}

// Define makes removal independent of the App lifecycle.
func (c *DeployUnrouteCmd) Define(cmd *command.Command) {
	cmd.Name("deploy:unroute").Summary("Remove this Project's managed HTTPS route and keep its services running")
}

// Run requires the last successful deployment to match before withdrawing a live domain.
func (c *DeployUnrouteCmd) Run(ctx context.Context) (runErr error) {
	unlock, err := lockDeployment()
	if err != nil {
		return err
	}
	defer unlock()
	target, err := deploymentDestination()
	if err != nil {
		return err
	}
	if target.Domain == "" {
		return errors.New("no managed domain saved for this Project")
	}
	history, err := readDeploymentHistory()
	if err != nil {
		return err
	}
	if target.Project != history.Active.Project || target.Domain != history.Active.Domain {
		return errors.New("the saved route differs from the last deployment")
	}
	var args []string
	if target.Host != "" {
		if _, err := provision.SSHArgs(target.Host); err != nil {
			return err
		}
		args = []string{"--host", "ssh://" + target.Host}
	}
	run := func(a ...string) (string, error) { return proxyDocker(ctx, args, a...) }
	id, err := run("info", "--format", "{{.ID}}")
	if err != nil {
		return err
	}
	if id == "" || id != history.Active.Daemon {
		return errors.New("Docker daemon differs from the saved deployment")
	}
	release, err := lockDeploymentHost(ctx, args, target.Project)
	if err != nil {
		return err
	}
	defer func() { runErr = errors.Join(runErr, release()) }()
	owner, err := run("container", "inspect", "--format", `{{index .Config.Labels "dev.goforj.proxy"}}`, proxyContainer)
	if err != nil || owner != "nginx-v1" {
		return fmt.Errorf("deploy:unroute requires a managed %s container on the saved host", proxyContainer)
	}
	if _, err := run("exec", proxyContainer, "ingress", "remove", "--project", target.Project, "--domain", target.Domain); err != nil {
		return err
	}
	network := target.Project + "-ingress"
	attached, err := run("inspect", "-f", `{{range $key, $_ := .NetworkSettings.Networks}}{{println $key}}{{end}}`, proxyContainer)
	if err != nil {
		return err
	}
	if slices.Contains(strings.Fields(attached), network) {
		if _, err := run("network", "disconnect", network, proxyContainer); err != nil {
			return err
		}
	}
	if err := forgetDomain(); err != nil {
		return fmt.Errorf("route removed but could not clear saved domain: %w", err)
	}
	console.Successf("Removed HTTPS route for %s", target.Domain)
	return nil
}

// forgetDomain preserves the other generated settings so a repeat deploy stays private.
func forgetDomain() error {
	path := deploymentDir + ".yml"
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var binding map[string]any
	if err := yaml.Unmarshal(raw, &binding); err != nil {
		return err
	}
	binding["domain"] = ""
	data, err := yaml.Marshal(binding)
	if err != nil {
		return err
	}
	return writeFileAtomically(path, append([]byte(deploymentHeader), data...), 0644)
}
