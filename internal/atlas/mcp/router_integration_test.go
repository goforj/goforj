//go:build integration

package mcp

import (
	"os"
	"path/filepath"
	"testing"

	mcpgo "github.com/mark3labs/mcp-go/mcp"
)

// TestRouterPublishedVersions exercises both CLI packaging formats and a pin change without restarting the router.
func TestRouterPublishedVersions(t *testing.T) {
	t.Setenv("GOFORJ_TOOLCHAIN", "auto")
	home := t.TempDir()
	for _, key := range []string{"HOME", "LOCALAPPDATA", "XDG_CACHE_HOME"} {
		t.Setenv(key, home)
	}
	r := &router{children: map[string]*worker{}, connect: connectWorker}
	defer r.close()
	first, second := t.TempDir(), t.TempDir()
	const tagged = "v0.54.0"
	const development = "v0.52.1-0.20261214025028-226b9e839b23"
	check := func(root, name, pin string) *worker {
		t.Helper()
		for file, body := range map[string]string{
			".goforj.yml": "project_name: " + name + "\nrender:\n  goforj_version: 0.24.0\n",
			"go.mod":      "module example.com/" + name + "\n\ngo 1.27.0\nrequire goforj.dev " + pin + "\n",
		} {
			if err := os.WriteFile(filepath.Join(root, file), []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
		}
		var req mcpgo.CallToolRequest
		req.Params.Name = "project-call"
		req.Params.Arguments = map[string]any{"project_root": root, "tool": "application-info"}
		result, err := r.handle(t.Context(), req)
		if err != nil || result.IsError {
			t.Fatalf("%s: %v, %+v", pin, err, result)
		}
		info, ok := result.StructuredContent.(map[string]any)
		if !ok || info["project"] != name || info["goforj_version"] != pin || info["cli_version"] != pin {
			t.Fatalf("incorrect Project: %#v", info)
		}
		key, err := filepath.EvalSymlinks(root)
		if err != nil {
			t.Fatal(err)
		}
		return r.children[key]
	}
	a := check(first, "one", tagged)
	b := check(second, "two", development)
	t.Setenv("GOPROXY", "off")
	if check(first, "one", tagged) != a {
		t.Fatal("unchanged pin restarted the worker")
	}
	if changed := check(first, "one", development); changed == a || changed == b || changed.target.Path != b.target.Path {
		t.Fatal("expected separate Project workers sharing the cached executable")
	}
}
