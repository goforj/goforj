package install

import (
	"context"
	"fmt"
	"os"

	"goforj.dev/command"
	"goforj.dev/internal/atlas"
)

// DoctorCmd reports local Atlas install health.
type DoctorCmd struct {
	Global bool
	probe  func(context.Context, string) mcpProbeResult
}

// Define declares the command metadata for DoctorCmd.
func (c *DoctorCmd) Define(cmd *command.Command) {
	cmd.Flag(&c.Global).Help("Check user-wide agent discovery and MCP registration")
	cmd.Name("atlas:doctor").Summary("Report Atlas install health")
}

// Run executes the Atlas install status check.
func (c *DoctorCmd) Run() error {
	if c.Global {
		return runDiscovery(discoveryCheck, false, nil, true, false, true)
	}
	ctx := context.Background()
	status, err := Status(ctx, StatusOptions{
		Root:    ".",
		Project: atlas.Project("."),
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stdout, "Atlas installed: %t\n", status.Installed)
	fmt.Fprintf(os.Stdout, "Project: %s\n", status.Project)
	if status.CLIVersion != "" {
		fmt.Fprintf(os.Stdout, "GoForj CLI: %s\n", status.CLIVersion)
	}
	if status.GoForjVersion != "" {
		fmt.Fprintf(os.Stdout, "GoForj: %s\n", status.GoForjVersion)
	}
	if status.DocsVersion != "" || status.DocsRevision != "" {
		fmt.Fprintf(os.Stdout, "Docs: %s %s\n", status.DocsVersion, status.DocsRevision)
	}
	fmt.Fprintf(os.Stdout, "Skills: %d/%d present", status.Skills.Present, status.Skills.Expected)
	if status.Skills.Stale {
		fmt.Fprint(os.Stdout, " (stale)")
	}
	fmt.Fprintln(os.Stdout)
	mcpConfigured := false
	for _, agent := range status.Agents {
		fmt.Fprintf(os.Stdout, "Agent %s: configured=%t guidelines=%t mcp_config=%t skills=%t\n", agent.Name, agent.Configured, agent.GuidelinesPresent, agent.MCPPresent, agent.SkillsPresent)
		mcpConfigured = mcpConfigured || (agent.Configured && agent.MCPPresent)
	}
	if mcpConfigured {
		probe := c.probe
		if probe == nil {
			probe = probeMCP
		}
		result := probe(ctx, ".")
		fmt.Fprintf(os.Stdout, "MCP server: executable=%t protocol=%t tools=%d ready=%t\n", result.Executable, result.Protocol, result.Tools, result.Ready)
		if result.Err != nil {
			status.Warnings = append(status.Warnings, "Atlas MCP is not ready: "+result.Err.Error())
		}
	}
	for _, warning := range status.Warnings {
		fmt.Fprintf(os.Stdout, "Warning: %s\n", warning)
	}
	return nil
}
