package forj

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestLegacyLighthousePreservesOwnerFiles ensures migration stops before rendering over user code.
func TestLegacyLighthousePreservesOwnerFiles(t *testing.T) {
	root := t.TempDir()
	owner := filepath.Join(root, "internal/lighthouse/custom.go")
	writeProjectRendererTestFile(t, owner, "package lighthouse")
	w, err := resolveProjectRenderWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	if err = w.inspectLighthouseLayout(); err == nil || !strings.Contains(err.Error(), "archive internal/lighthouse") {
		t.Fatalf("migration guidance: %v", err)
	}
	if got := readPrimitiveRendererFile(t, owner); got != "package lighthouse" {
		t.Fatalf("owner file changed: %q", got)
	}
}
