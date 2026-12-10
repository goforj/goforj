package forj

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestLegacyLighthousePreservesOwnerFiles ensures migration stops before rendering over user code.
func TestLegacyLighthousePreservesOwnerFiles(t *testing.T) {
	for _, path := range []string{"internal/http/lighthouse.go", "internal/lighthouse/custom.go", "internal/jobs/lighthouse.go", "internal/schedules/lighthouse.go"} {
		t.Run(path, func(t *testing.T) {
			root := t.TempDir()
			owner := filepath.Join(root, path)
			writeProjectRendererTestFile(t, owner, "// project-specific operator command")
			w, err := resolveProjectRenderWorkspace(root)
			if err != nil {
				t.Fatal(err)
			}
			archive := path
			if strings.HasPrefix(path, "internal/lighthouse/") {
				archive = "internal/lighthouse"
			}
			if err = w.inspectLighthouseLayout(); err == nil || !strings.Contains(err.Error(), "archive "+archive) {
				t.Fatalf("migration guidance: %v", err)
			}
			if got := readPrimitiveRendererFile(t, owner); got != "// project-specific operator command" {
				t.Fatalf("owner file changed: %q", got)
			}
		})
	}
}
