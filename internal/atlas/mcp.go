package atlas

import (
	"goforj.dev/command"
	"goforj.dev/internal/atlas/mcp"
	"goforj.dev/version"
)

// MCPCmd starts the Atlas MCP server over stdio.
type MCPCmd struct{}

// Signature defines the command metadata for MCPCmd.
func (c *MCPCmd) Signature(cmd *command.Command) {
	cmd.Define("atlas:mcp", "Start the Atlas MCP server")
	cmd.Hidden()
}

// Run starts Atlas MCP over stdio. Stdout must stay reserved for MCP JSON-RPC.
func (*MCPCmd) Run() error {
	return mcp.ServeStdio(mcp.Server{
		Project:     Project("."),
		Diagnostics: Diagnostics("."),
		Inventory:   Inventory("."),
		Version:     version.String(),
	})
}
