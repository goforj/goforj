//go:build integration

package mcp

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/client"
	mcpgo "github.com/mark3labs/mcp-go/mcp"
	"goforj.dev/internal/testkit"
)

// TestRouterUsesInvokedCLI checks real workers offline across Projects and dependency changes.
func TestRouterUsesInvokedCLI(t *testing.T) {
	binary := testkit.EnsureIntegrationForjBinary(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, binary, "--version").Output()
	if err != nil {
		t.Fatal(err)
	}
	cliVersion := strings.Fields(string(out))[0]
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOFORJ_TOOLCHAIN", "auto")
	c, err := client.NewStdioMCPClient(binary, nil, "atlas:mcp", "--router")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var init mcpgo.InitializeRequest
	init.Params.ProtocolVersion = mcpgo.LATEST_PROTOCOL_VERSION
	init.Params.ClientInfo = mcpgo.Implementation{Name: "test", Version: "1"}
	if _, err := c.Initialize(ctx, init); err != nil {
		t.Fatal(err)
	}
	check := func(root, name, pin, replace, want string) {
		t.Helper()
		for file, body := range map[string]string{
			".goforj.yml": "project_name: " + name + "\nrender:\n  goforj_version: 0.24.0\n",
			"go.mod":      "module example.com/" + name + "\n\ngo 1.27.0\nrequire goforj.dev " + pin + "\n" + replace,
		} {
			if err := os.WriteFile(filepath.Join(root, file), []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
		}
		var req mcpgo.CallToolRequest
		req.Params.Name = "project-tools"
		req.Params.Arguments = map[string]any{"project_root": root}
		list, err := c.CallTool(ctx, req)
		if err != nil || list.IsError {
			t.Fatalf("discovery: %v, %+v", err, list)
		}
		if tools, ok := list.StructuredContent.(map[string]any); !ok || tools["version"] != cliVersion {
			t.Fatalf("unexpected tool version: %v", tools["version"])
		}
		req.Params.Name = "project-call"
		req.Params.Arguments = map[string]any{"project_root": root, "tool": "application-info"}
		result, err := c.CallTool(ctx, req)
		if err != nil || result.IsError {
			t.Fatalf("%s: %v, %+v", pin, err, result)
		}
		info, ok := result.StructuredContent.(map[string]any)
		if !ok || info["project"] != name || info["goforj_version"] != want || info["cli_version"] != cliVersion {
			t.Fatalf("incorrect Project: %#v", info)
		}
	}
	first, second := t.TempDir(), t.TempDir()
	check(first, "one", "v0.54.0", "", "v0.54.0")
	check(second, "two", "v0.9999.0", "", "v0.9999.0")
	check(first, "one", "v0.54.0", "replace goforj.dev => goforj.dev v0.53.0\n", "v0.53.0")
	check(first, "one", "v0.54.0", "replace goforj.dev => ../checkout\n", "")
}
