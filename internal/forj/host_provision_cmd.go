package forj

import (
	"context"
	"os"

	"goforj.dev/command"
	"goforj.dev/internal/provision"
)

// HostProvisionCmd prepares a fresh host independently of any Project.
type HostProvisionCmd struct {
	Host              string
	DryRun            bool
	GrantDockerAccess bool
}

// Define exposes privileged login changes separately from package installation.
func (c *HostProvisionCmd) Define(cmd *command.Command) {
	cmd.Name("host:provision").Summary("Set up Docker over SSH on Debian 13 or Ubuntu 24.04")
	cmd.Description(`Inspect the host first, then omit --dry-run to apply the plan.
  forj host:provision deploy@server.example.com --dry-run

Installation requires root or passwordless sudo. To provision and deploy from
the Project root in one command, run forj deploy --host deploy@server.example.com --provision.`)
	cmd.Arg(&c.Host).Help("SSH destination [user@]host[:port]")
	cmd.Flag(&c.DryRun).Help("Inspect the host and show the installation plan without changing it")
	cmd.Flag(&c.GrantDockerAccess).Help("Add the SSH user to the docker group during installation (root-equivalent access)")
}

// Run uses the same SSH identity and configuration as Docker deployments.
func (c *HostProvisionCmd) Run(ctx context.Context) error {
	return provision.Host(ctx, c.Host, c.DryRun, c.GrantDockerAccess, os.Stdout)
}
