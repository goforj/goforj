package mcp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/client"
	mcpgo "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"goforj.dev/internal/atlas/config"
)

// TestRouterBoundaries ensures the caller cannot use an implicit root, an opted-out Project or a stale worker.
func TestRouterBoundaries(t *testing.T) {
	root := t.TempDir()
	for _, path := range []string{".", root} {
		if _, err := routerRoot(path); err == nil {
			t.Fatalf("accepted %q", path)
		}
	}
	for _, file := range []string{".goforj.yml", "go.mod"} {
		if err := os.WriteFile(filepath.Join(root, file), []byte{}, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := config.Save(root, config.Config{}); err != nil {
		t.Fatal(err)
	}
	if _, err := routerRoot(root); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("expected disabled MCP: %v", err)
	}
	if err := config.Save(root, config.Default()); err != nil {
		t.Fatal(err)
	}
	r := &router{}
	if _, err := r.acquire(t.Context(), root); err == nil || !strings.Contains(err.Error(), "no goforj.dev") {
		t.Fatalf("accepted unpinned Project: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("require goforj.dev latest\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.acquire(t.Context(), root); err == nil {
		t.Fatal("accepted malformed manifest")
	}
	if _, err := r.acquire(t.Context(), t.TempDir()); !os.IsNotExist(err) {
		t.Fatalf("missing manifest: %v", err)
	}
}

// TestRouterPool exercises negotiation, routing, eviction and capability filtering without external releases.
func TestRouterPool(t *testing.T) {
	const workerVersion = "v0.99.0"
	starts := 0
	r := &router{children: map[string]*worker{}, connect: func(root string) (*client.Client, error) {
		starts++
		s := server.NewMCPServer("atlas", workerVersion+" (1234567)", server.WithToolCapabilities(false))
		s.AddTool(baseTool("application-info", "info"), func(_ context.Context, _ mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
			return jsonResult(map[string]string{"project": root, "goforj_version": "v0.24.0", "cli_version": workerVersion})
		})
		s.AddTool(mcpgo.NewTool("unverified"), func(_ context.Context, _ mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
			return mcpgo.NewToolResultError("unexpected tool"), nil
		})
		c, err := client.NewInProcessClient(s)
		if err != nil {
			return nil, err
		}
		return c, c.Start(t.Context())
	}}
	defer r.close()
	for i := range 5 {
		root := t.TempDir()
		for file, content := range map[string]string{
			".goforj.yml": "project_name: demo\n",
			"go.mod":      "module example.org/demo\nrequire goforj.dev v0.24.0\n",
		} {
			if err := os.WriteFile(filepath.Join(root, file), []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
		}
		path, err := filepath.EvalSymlinks(root)
		if err != nil {
			t.Fatal(err)
		}
		call := func(name, tool string, args any) *mcpgo.CallToolResult {
			t.Helper()
			var req mcpgo.CallToolRequest
			req.Params.Name = name
			req.Params.Arguments = map[string]any{"project_root": root, "tool": tool, "arguments": args}
			result, err := r.handle(t.Context(), req)
			if err != nil {
				t.Fatal(err)
			}
			return result
		}
		list := call("project-tools", "", nil)
		if list.IsError || len(r.children[path].tools) != 1 {
			t.Fatalf("discovery: %v", list)
		}
		if metadata, ok := list.StructuredContent.(map[string]any); !ok || metadata["version"] != workerVersion {
			t.Fatalf("discovery should report the worker version, got %v", metadata["version"])
		}
		got := call("project-call", "application-info", nil)
		info, ok := got.StructuredContent.(map[string]any)
		if !ok || info["project"] != path || info["goforj_version"] != "v0.24.0" || info["cli_version"] != workerVersion {
			t.Fatalf("incorrect application info: %v", got)
		}
		if !call("project-call", "unverified", nil).IsError || !call("project-call", "application-info", "bad").IsError {
			t.Fatal("accepted invalid call")
		}
		if starts != i+1 || len(r.children) > 4 {
			t.Fatalf("starts=%d children=%d", starts, len(r.children))
		}
	}
	for root, w := range r.children {
		if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("require goforj.dev v0.25.0\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if got, err := r.acquire(t.Context(), root); err != nil || got == w {
			t.Fatalf("did not replace stale worker: %v", err)
		}
		break
	}
	r.close()
	if len(r.children) != 0 {
		t.Fatal("worker leak")
	}
}
