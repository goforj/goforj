//go:build integration

package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"goforj.dev/internal/testkit"
)

// TestInvokedCLI exercises both Atlas paths and a regular command without a matching CLI in the cache.
func TestInvokedCLI(t *testing.T) {
	binary := testkit.EnsureIntegrationForjBinary(t)
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOFORJ_TOOLCHAIN", "auto")
	writeDiscoveryFile(t, ".goforj.yml", "project_name: Demo\nmodule_name: example.org/demo\nrender:\n  components: [cli]\n")
	run := func(args ...string) string {
		t.Helper()
		out, err := exec.CommandContext(t.Context(), binary, args...).CombinedOutput()
		if err != nil || strings.Contains(string(out), "offline guidance") {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	version := strings.Fields(run("--version"))[0]
	for _, replacement := range []string{"", "replace goforj.dev => ../checkout\n"} {
		writeDiscoveryFile(t, "go.mod", "module example.org/demo\n\ngo 1.27.0\nrequire goforj.dev v0.9999.0\n"+replacement)
		run("build", "--help")
		for _, command := range []string{"atlas:install", "atlas:update"} {
			run(command, "--agent", "codex", "--no-global", "--no-interaction", "--dry-run")
			run(command, "--agent", "codex", "--no-global", "--no-interaction")
		}
		data, err := os.ReadFile(filepath.Join(root, "AGENTS.md"))
		if err != nil || !strings.Contains(string(data), "GoForj CLI at guidance generation: `"+version+"`") {
			t.Fatalf("guidance missing invoked CLI version %q: %v", version, err)
		}
	}
}
