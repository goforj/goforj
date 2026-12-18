package atlas

import (
	"goforj.dev/command"
	"goforj.dev/internal/atlas/mcp"
	"goforj.dev/version"
)

// MCPCmd starts the Atlas MCP server over stdio.
type MCPCmd struct{ Router bool }

// Define declares the command metadata for MCPCmd.
func (c *MCPCmd) Define(cmd *command.Command) {
	cmd.Name("atlas:mcp").Summary("Start the Atlas MCP server")
	cmd.Flag(&c.Router).Help("Run an isolated Atlas server for each Project using this CLI")
	cmd.Hidden()
}

// Run starts Atlas MCP over stdio. Stdout must stay reserved for MCP JSON-RPC.
func (c *MCPCmd) Run() error {
	if c.Router {
		return mcp.ServeRouter()
	}
	return mcp.ServeStdio(mcp.Server{
		Project:     Project("."),
		Diagnostics: Diagnostics("."),
		Inventory:   Inventory("."),
		Version:     version.String(),
	})
}
