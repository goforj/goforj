package mcp

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/client/transport"
	mcpgo "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"goforj.dev/internal/atlas/config"
	"goforj.dev/version"
	"golang.org/x/mod/modfile"
)

// router serializes access to the bounded process pool so eviction never closes an active call.
type router struct {
	mu       sync.Mutex
	children map[string]*worker
	connect  func(string) (*client.Client, error)
}

// worker holds the capabilities negotiated with one isolated Project process.
type worker struct {
	manifest   []byte
	cliVersion string
	client     *client.Client
	tools      []mcpgo.Tool
	used       time.Time
}

// ServeRouter uses the running CLI for each Project while isolating working directories.
func ServeRouter() error {
	r := &router{children: make(map[string]*worker), connect: connectWorker}
	defer r.close()
	s := server.NewMCPServer("goforj-router", version.String(), server.WithToolCapabilities(false), server.WithRecovery())
	root := mcpgo.WithString("project_root", mcpgo.Required(), mcpgo.Description("Absolute path of the target GoForj Project containing .goforj.yml and go.mod."))
	s.AddTool(baseTool("project-tools", "List read-only Atlas tools and input schemas for this GoForj Project.", root), r.handle)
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

// handle rechecks the Project for every request, including calls after an upgrade in the same session.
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
		return mcpgo.NewToolResultJSON(map[string]any{"project_root": root, "version": w.cliVersion, "tools": w.tools})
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
		return result, nil
	}
	return mcpgo.NewToolResultError(fmt.Sprintf("Atlas %s does not advertise %q. Check project-tools.", w.cliVersion, name)), nil
}

// acquire refreshes Project metadata when go.mod changes without changing executables.
func (r *router) acquire(ctx context.Context, root string) (*worker, error) {
	path := filepath.Join(root, "go.mod")
	manifest, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if w := r.children[root]; w != nil {
		if bytes.Equal(w.manifest, manifest) {
			w.used = time.Now()
			return w, nil
		}
		r.drop(root)
	}
	file, err := modfile.Parse(path, manifest, nil)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(file.Require, func(req *modfile.Require) bool { return req.Mod.Path == "goforj.dev" }) {
		return nil, fmt.Errorf("go.mod has no goforj.dev requirement")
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
	c, err := r.connect(root)
	if err != nil {
		return nil, err
	}
	var init mcpgo.InitializeRequest
	init.Params.ProtocolVersion = mcpgo.LATEST_PROTOCOL_VERSION
	init.Params.ClientInfo = mcpgo.Implementation{Name: "goforj-router", Version: version.String()}
	initialized, err := c.Initialize(ctx, init)
	if err != nil {
		c.Close()
		return nil, fmt.Errorf("initialize Atlas: %w", err)
	}
	// A CLI update can replace the executable while this router is still running.
	cliVersion, _, _ := strings.Cut(initialized.ServerInfo.Version, " ")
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
		return nil, fmt.Errorf("Atlas %s has no read-only tools", cliVersion)
	}
	w := &worker{
		manifest:   manifest,
		cliVersion: cliVersion,
		client:     c,
		tools:      tools,
		used:       time.Now(),
	}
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
func connectWorker(root string) (*client.Client, error) {
	path, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return client.NewStdioMCPClientWithOptions(path, nil, []string{"atlas:mcp"}, transport.WithCommandFunc(func(ctx context.Context, command string, _ []string, args []string) (*exec.Cmd, error) {
		cmd := exec.CommandContext(ctx, command, args...)
		cmd.Dir = root
		return cmd, nil
	}))
}
