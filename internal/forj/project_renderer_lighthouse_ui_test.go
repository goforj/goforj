package forj

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/goforj/goforj/project"
	"gopkg.in/yaml.v3"
)

// TestRenderLighthouseUsesSharedAssets keeps rerenders independent of legacy owner assets.
func TestRenderLighthouseUsesSharedAssets(t *testing.T) {
	root := t.TempDir()
	config := &project.Config{
		ProjectName:  "Lighthouse Assets",
		GoModuleName: "example.com/lighthouse-assets",
		Render:       project.RenderConfig{Components: project.Components{WebAPI: true}},
	}
	data, err := yaml.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".goforj.yml"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	renderer := unitProjectRenderer(t)
	if err := renderer.Render(ComponentRenderInput{renderAll: true, root: root}); err != nil {
		t.Fatal(err)
	}
	assetDir := filepath.Join(root, "internal/lighthouse/ui/dist")
	if _, err := os.Stat(assetDir); !os.IsNotExist(err) {
		t.Fatalf("fresh project received copied assets: %v", err)
	}
	uiPath := filepath.Join(root, "internal/lighthouse/ui.go")
	first, err := os.ReadFile(uiPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(first), `"github.com/goforj/goforj/lighthouseui"`) || strings.Contains(string(first), "go:embed") {
		t.Fatalf("unexpected UI integration:\n%s", first)
	}
	if err := os.MkdirAll(assetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	customPath := filepath.Join(root, "internal/lighthouse/ui_custom.go")
	customSource := "package lighthouse\n// App-owned UI integration.\n"
	if err := os.WriteFile(customPath, []byte(customSource), 0o644); err != nil {
		t.Fatal(err)
	}
	ownerPath := filepath.Join(assetDir, "custom.js")
	if err := os.WriteFile(ownerPath, []byte("owner's custom bundle"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The previous renderer produced this embed file alongside dist, which may now contain owner edits.
	legacyUI := "package lighthouse\nimport \"embed\"\n//go:embed ui/dist/*\nvar uiFS embed.FS\n"
	if err := os.WriteFile(uiPath, []byte(legacyUI), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := renderer.Render(ComponentRenderInput{renderAll: true, root: root}); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(uiPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(after) {
		t.Fatal("rerender retained the legacy embed")
	}
	custom, err := os.ReadFile(customPath)
	if err != nil || string(custom) != customSource {
		t.Fatalf("rerender changed custom UI integration: %s, %v", custom, err)
	}
	owner, err := os.ReadFile(ownerPath)
	if err != nil || string(owner) != "owner's custom bundle" {
		t.Fatalf("rerender changed owner asset: %s, %v", owner, err)
	}
}
