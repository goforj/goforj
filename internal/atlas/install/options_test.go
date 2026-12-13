package install

import (
	"testing"

	"goforj.dev/internal/commandtest"
)

// TestUpdateCmdParsesTriStateSurfaces proves omitted, enabled, and disabled selections remain distinguishable at the CLI boundary.
func TestUpdateCmdParsesTriStateSurfaces(t *testing.T) {
	var root struct {
		Update UpdateCmd
	}
	if _, err := commandtest.Parse(t.Context(), []string{"atlas:update", "--guidelines=false", "--skills"}, &root.Update); err != nil {
		t.Fatalf("Parse(): %v", err)
	}
	if root.Update.Guidelines == nil || *root.Update.Guidelines {
		t.Fatalf("guidelines = %#v, want explicit false", root.Update.Guidelines)
	}
	if root.Update.Skills == nil || !*root.Update.Skills {
		t.Fatalf("skills = %#v, want explicit true", root.Update.Skills)
	}
	if root.Update.MCP != nil {
		t.Fatalf("MCP = %#v, want omitted", root.Update.MCP)
	}
}
