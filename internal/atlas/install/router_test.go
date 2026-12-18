package install

import (
	"os"
	"strings"
	"testing"

	"goforj.dev/internal/atlas/agents"
)

// TestGlobalRouterLifecycle checks native formats and protects user edits during removal.
func TestGlobalRouterLifecycle(t *testing.T) {
	isolateDiscovery(t)
	run := discoveryRun{out: os.Stdout}
	for _, a := range agents.Builtins() {
		path, err := a.RouterPath()
		if err != nil {
			t.Fatal(err)
		}
		prior := `{"other":9007199254740993}`
		marker := "9007199254740993"
		if a == agents.Codex {
			prior = "# Keep this comment\n[other]\nvalue = true\n"
			marker = "# Keep this comment"
		}
		writeFile(t, path, prior)
		if err := run.manageRouter(a, discoveryInstall, true); err != nil || readFile(t, path) != prior {
			t.Fatalf("preview %s: %v", a, err)
		}
		if err := run.manageRouter(a, discoveryInstall, false); err != nil {
			t.Fatal(err)
		}
		first := readFile(t, path)
		for _, token := range []string{marker, "goforj-router", "--router", "atlas:mcp"} {
			if !strings.Contains(first, token) {
				t.Errorf("%s missing %q", path, token)
			}
		}
		if err := run.manageRouter(a, discoveryInstall, false); err != nil || readFile(t, path) != first {
			t.Fatalf("duplicate %s: %v", a, err)
		}
		custom := strings.Replace(first, "--router", "--custom", 1)
		writeFile(t, path, custom)
		for _, action := range []discoveryAction{discoveryInstall, discoveryUpdate, discoveryRemove} {
			if err := run.manageRouter(a, action, false); err == nil || readFile(t, path) != custom {
				t.Fatalf("lost custom %s settings", a)
			}
		}
		writeFile(t, path, first)
		if err := run.manageRouter(a, discoveryRemove, false); err != nil {
			t.Fatal(err)
		}
		if body := readFile(t, path); strings.Contains(body, "goforj-router") || !strings.Contains(body, marker) {
			t.Errorf("incorrect removal in %s", path)
		}
	}
}

// TestDiscoveryWithoutMCP does not install a launcher for an offline selection.
func TestDiscoveryWithoutMCP(t *testing.T) {
	isolateDiscovery(t)
	InstallDiscovery([]string{"codex"}, false, false)
	path, err := agents.Codex.RouterPath()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("unexpected router at %s", path)
	}
}
