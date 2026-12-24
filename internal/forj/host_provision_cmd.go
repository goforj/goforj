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
	cmd.Name("host:provision").Summary("Prepare a fresh Debian 13 or Ubuntu 24.04 Docker host over SSH")
	cmd.Arg(&c.Host).Help("SSH destination [user@]host[:port]")
	cmd.Flag(&c.DryRun).Help("Inspect the host and show the installation plan without changing it")
	cmd.Flag(&c.GrantDockerAccess).Help("Add the SSH user to the docker group during installation (root-equivalent access)")
}

// Run uses the same SSH identity and configuration as Docker deployments.
func (c *HostProvisionCmd) Run(ctx context.Context) error {
	return provision.Host(ctx, c.Host, c.DryRun, c.GrantDockerAccess, os.Stdout)
}
