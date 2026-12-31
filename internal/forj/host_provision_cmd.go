package forj

import (
	"context"
	"os"

	"goforj.dev/command"
	"goforj.dev/internal/provision"
)

// HostProvisionCmd prepares Docker and Compose independently of any Project.
type HostProvisionCmd struct {
	Host              string
	DryRun            bool
	GrantDockerAccess bool
}

// Define exposes privileged login changes separately from package installation.
func (c *HostProvisionCmd) Define(cmd *command.Command) {
	cmd.Name("host:provision").Group("deploy").Summary("Set up Docker and Compose over SSH on Debian 13 or Ubuntu 24.04")
	cmd.Description(`Inspect the host first, then omit --dry-run to apply the plan.
  forj host:provision deploy@server.example.com --dry-run

Installation requires root or passwordless sudo. If Docker already works,
GoForj can install just the Compose plugin without changing group membership.

To set up a new server and deploy from your Project in one step, run
  forj deploy --host root@server.example.com --provision`)
	cmd.Arg(&c.Host).Help("SSH destination [user@]host[:port]")
	cmd.Flag(&c.DryRun).Help("Inspect the host and show the installation plan without changing it")
	cmd.Flag(&c.GrantDockerAccess).Help("Add the SSH user to the docker group when installing the engine (root-equivalent access)")
}

// Run uses the same SSH identity and configuration as Docker deployments.
func (c *HostProvisionCmd) Run(ctx context.Context) error {
	return provision.Host(ctx, c.Host, c.DryRun, c.GrantDockerAccess, os.Stdout)
}
