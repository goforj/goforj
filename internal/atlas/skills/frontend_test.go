package skills

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"goforj.dev/internal/atlas/agents"
	"goforj.dev/internal/atlas/project"
)

// TestFrontendReviewScope checks that invalid targets stop before browser or dependency setup.
func TestFrontendReviewScope(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is required to run the installed browser audit")
	}
	root := t.TempDir()
	_, err = Write(WriteOptions{
		Root:    root,
		Agent:   agents.Codex,
		Project: project.Project{Name: "sample", FrontendKit: "vue"},
	})
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(agents.Codex.SkillsPath(root), "goforj-ui-quality-gates", "review.mjs")
	for _, tc := range []struct{ base, path, want string }{
		{"https://example.com", "/", "loopback HTTP server"},
		{"http://user@localhost", "/", "loopback HTTP server"},
		{"file:///tmp", "/", "loopback HTTP server"},
		{"http://127.0.0.1", "//example.com", "same-origin paths"},
		{"http://localhost", "http://localhost:8081", "same-origin paths"},
		{"http://localhost", "http://user@localhost", "same-origin paths"},
	} {
		t.Run(tc.base+tc.path, func(t *testing.T) {
			cmd := exec.Command(node, script, tc.base, root, tc.path)
			cmd.Dir = root
			cmd.Env = append(cmd.Environ(), "ATLAS_UI_OFFLINE=1")
			out, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(out), tc.want) {
				t.Fatalf("expected %q, got %v: %s", tc.want, err, out)
			}
		})
	}
}
