package mcp

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/client/transport"
	mcpgo "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"goforj.dev/internal/atlas/config"
	"goforj.dev/internal/toolchain"
	"goforj.dev/version"
)

// router serializes access to the bounded process pool so eviction never closes an active call.
type router struct {
	mu       sync.Mutex
	children map[string]*worker
	connect  func(string, toolchain.Target) (*client.Client, error)
}

// worker holds the capabilities negotiated with one Project's exact CLI.
type worker struct {
	target toolchain.Target
	client *client.Client
	tools  []mcpgo.Tool
	used   time.Time
}

// ServeRouter exposes stable tools even when Projects implement different Atlas protocols.
func ServeRouter() error {
	r := &router{children: make(map[string]*worker), connect: connectWorker}
	defer r.close()
	s := server.NewMCPServer("goforj-router", version.String(), server.WithToolCapabilities(false), server.WithRecovery())
	root := mcpgo.WithString("project_root", mcpgo.Required(), mcpgo.Description("Absolute path of the target GoForj Project containing .goforj.yml and go.mod."))
	s.AddTool(baseTool("project-tools", "List read-only Atlas tools and input schemas for this GoForj Project's framework version.", root), r.handle)
	s.AddTool(baseTool("project-call", "Call a read-only tool advertised by project-tools for this GoForj Project.", root, mcpgo.WithString("tool", mcpgo.Required()), mcpgo.WithObject("arguments", mcpgo.Description("Arguments matching the selected tool's input schema."))), r.handle)
	return server.ServeStdio(s)
}

// routerRoot prevents a client from implicitly using the launch directory or bypassing a Project opt-out.
func routerRoot(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("project_root must be an absolute Project directory")
	}
	root, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	for _, name := range []string{".goforj.yml", "go.mod"} {
		info, err := os.Lstat(filepath.Join(root, name))
		if err != nil || !info.Mode().IsRegular() {
			return "", fmt.Errorf("expected a regular %s in %s", name, root)
		}
	}
	cfg, err := config.Load(root)
	if err != nil {
		return "", err
	}
	if !cfg.Features.MCP {
		return "", fmt.Errorf("Atlas MCP is disabled for %s", root)
	}
	return root, nil
}

// handle rechecks the pin for every request, including calls after an upgrade in the same session.
func (r *router) handle(ctx context.Context, req mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
	root, err := routerRoot(req.GetString("project_root", ""))
	if err != nil {
		return mcpgo.NewToolResultError(err.Error()), nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	w, err := r.acquire(ctx, root)
	if err != nil {
		return mcpgo.NewToolResultError(fmt.Sprintf("Atlas unavailable for %s: %v. Use the Project instructions and skills.", root, err)), nil
	}
	if req.Params.Name == "project-tools" {
		return mcpgo.NewToolResultJSON(map[string]any{"project_root": root, "version": w.target.Version, "tools": w.tools})
	}
	name := req.GetString("tool", "")
	for _, t := range w.tools {
		if t.Name != name {
			continue
		}
		args, ok := req.GetArguments()["arguments"].(map[string]any)
		if !ok && req.GetArguments()["arguments"] != nil {
			return mcpgo.NewToolResultError("arguments must be an object"), nil
		}
		var call mcpgo.CallToolRequest
		call.Params.Name = name
		call.Params.Arguments = args
		result, err := w.client.CallTool(ctx, call)
		if err != nil {
			r.drop(root)
			return mcpgo.NewToolResultError(err.Error()), nil
		}
		if name == "application-info" && !result.IsError {
			if info, ok := result.StructuredContent.(map[string]any); ok {
				// Older Atlas versions returned the scaffold creation stamp in goforj_version.
				if _, exists := info["cli_version"]; !exists {
					info["scaffold_version"] = info["goforj_version"]
					info["goforj_version"] = w.target.Version
					info["cli_version"] = w.target.Version
					return jsonResult(info)
				}
			}
		}
		return result, nil
	}
	return mcpgo.NewToolResultError(fmt.Sprintf("Atlas %s does not advertise %q. Check project-tools.", w.target.Version, name)), nil
}

// acquire limits the number of idle servers and replaces stale versions before dispatch.
func (r *router) acquire(ctx context.Context, root string) (*worker, error) {
	target, err := toolchain.Resolve(ctx, root)
	if err != nil {
		return nil, err
	}
	if target.Version == "" {
		return nil, fmt.Errorf("go.mod has no goforj.dev requirement")
	}
	if w := r.children[root]; w != nil {
		if w.target == target {
			w.used = time.Now()
			return w, nil
		}
		r.drop(root)
	}
	if len(r.children) >= 4 {
		oldest := ""
		for key, w := range r.children {
			if oldest == "" || w.used.Before(r.children[oldest].used) {
				oldest = key
			}
		}
		r.drop(oldest)
	}
	c, err := r.connect(root, target)
	if err != nil {
		return nil, err
	}
	var init mcpgo.InitializeRequest
	init.Params.ProtocolVersion = mcpgo.LATEST_PROTOCOL_VERSION
	init.Params.ClientInfo = mcpgo.Implementation{Name: "goforj-router", Version: version.String()}
	if _, err := c.Initialize(ctx, init); err != nil {
		c.Close()
		return nil, fmt.Errorf("initialize Atlas %s: %w", target.Version, err)
	}
	list, err := c.ListTools(ctx, mcpgo.ListToolsRequest{})
	if err != nil {
		c.Close()
		return nil, err
	}
	tools := slices.DeleteFunc(list.Tools, func(t mcpgo.Tool) bool {
		return t.Annotations.ReadOnlyHint == nil || !*t.Annotations.ReadOnlyHint
	})
	if len(tools) == 0 {
		c.Close()
		return nil, fmt.Errorf("Atlas %s has no read-only tools", target.Version)
	}
	w := &worker{target: target, client: c, tools: tools, used: time.Now()}
	r.children[root] = w
	return w, nil
}

// drop reaps a child before forgetting its connection.
func (r *router) drop(root string) {
	r.children[root].client.Close()
	delete(r.children, root)
}

// close releases all Project processes when the agent disconnects.
func (r *router) close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for root := range r.children {
		r.drop(root)
	}
}

// connectWorker isolates each server in its own working directory.
func connectWorker(root string, target toolchain.Target) (*client.Client, error) {
	var err error
	path := target.Path
	if path == "" {
		path, err = os.Executable()
		if err != nil {
			return nil, err
		}
	}
	return client.NewStdioMCPClientWithOptions(path, nil, []string{"atlas:mcp"}, transport.WithCommandFunc(func(ctx context.Context, command string, _ []string, args []string) (*exec.Cmd, error) {
		cmd := exec.CommandContext(ctx, command, args...)
		cmd.Dir = root
		cmd.Env = target.Environment(cmd.Environ())
		return cmd, nil
	}))
}
