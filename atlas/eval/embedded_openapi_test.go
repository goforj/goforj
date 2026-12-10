package eval

import (
	"crypto/sha256"
	"fmt"
	"testing"
)

// TestChangedOpenAPIEmbeds covers only the outputs of trusted build commands.
func TestChangedOpenAPIEmbeds(t *testing.T) {
	commands := standardSurfaceCommandsWithBuilds([][]string{{"forj", "build"}, {"forj", "admin", "build"}, {"forj", "other", "route:list"}})
	var changes []ProjectChange
	for _, name := range []string{"cmd/app/openapi.json", "cmd/admin/openapi.json", "cmd/other/openapi.json", "cmd/app/custom.json", "docs/openapi.json"} {
		changes = append(changes, ProjectChange{Path: name, After: ProjectPathState{Kind: "file"}})
	}
	for _, kind := range []string{"directory", "symlink", ""} {
		changes = append(changes, ProjectChange{Path: "cmd/app/openapi.json", After: ProjectPathState{Kind: kind}})
	}
	for _, before := range []ProjectPathState{{Kind: "symlink"}, {Kind: "file", Mode: 0o600}} {
		changes = append(changes, ProjectChange{Path: "cmd/app/openapi.json", Before: before, After: ProjectPathState{Kind: "file", Mode: 0o644}})
	}
	changes = append(changes, ProjectChange{Path: "cmd/app/openapi.json", After: ProjectPathState{Kind: "file", Mode: 0o755}})
	got := changedOpenAPIEmbeds(commands, changes)
	if len(got) != 2 || got[0].change != changes[0] || got[0].index != "build/openapi.json" || got[1].change != changes[1] || got[1].index != "build/admin/openapi.json" {
		t.Fatalf("derived documents = %#v", got)
	}
}

// TestOpenAPIEmbedRegeneration requires the original candidate file to match the independently built index.
func TestOpenAPIEmbedRegeneration(t *testing.T) {
	const index = "build/openapi.json"
	body := []byte("generated document")
	doc := embeddedOpenAPI{index: index, change: ProjectChange{Path: "cmd/app/openapi.json", After: ProjectPathState{Kind: "file", Digest: fmt.Sprintf("sha256:%x", sha256.Sum256(body))}}}
	for _, tc := range []struct {
		name   string
		files  map[string][]byte
		status EndpointStatus
	}{
		{"generated", map[string][]byte{index: body}, EndpointPassed},
		{"modified", map[string][]byte{index: []byte("different")}, EndpointFailed},
		{"missing", nil, EndpointFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner := &fakeCommandRunner{files: tc.files}
			checks := runStandardProjectChecks(t.Context(), runner, VerifierProject{}, defaultWireBuildCommands(), []embeddedOpenAPI{doc})
			if len(checks) < 2 || checks[1].ID != "openapi-output-parity" || checks[1].Status != tc.status {
				t.Fatalf("checks = %#v", checks)
			}
		})
	}
}
