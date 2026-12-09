package forj

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/goforj/goforj/project"
	"gopkg.in/yaml.v3"
)

// TestRenderLighthouseUsesSharedAssets keeps legacy bundles active until their owner retires them.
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
	if _, err := os.Stat(uiPath); !os.IsNotExist(err) {
		t.Fatal("fresh App received an adapter")
	}
	ownerTestPath := filepath.Join(root, "internal/lighthouse/ui_test.go")
	if _, err := os.Stat(ownerTestPath); !os.IsNotExist(err) {
		t.Fatalf("fresh Project received framework UI regression tests: %v", err)
	}
	ownerTestSource := "package lighthouse\n\n// This file belongs to the application.\n"
	writeProjectRendererTestFile(t, ownerTestPath, ownerTestSource)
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
	writeProjectRendererTestFile(t, filepath.Join(assetDir, "assets", "custom.css"), "body {}")
	writeProjectRendererTestFile(t, filepath.Join(assetDir, "index.html"), "<html>custom dashboard</html>")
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
	if !strings.Contains(string(after), "go:embed ui/dist/* ui/dist/assets/*") || !strings.Contains(string(after), `lighthouseui.Embedded`) {
		t.Fatal("rerender stopped serving the existing local bundle")
	}
	custom, err := os.ReadFile(customPath)
	if err != nil || string(custom) != customSource {
		t.Fatalf("rerender changed custom UI integration: %s, %v", custom, err)
	}
	owner, err := os.ReadFile(ownerPath)
	if err != nil || string(owner) != "owner's custom bundle" {
		t.Fatalf("rerender changed owner asset: %s, %v", owner, err)
	}
	if err := renderer.Render(ComponentRenderInput{renderAll: true, root: root}); err != nil {
		t.Fatal(err)
	}
	repeated, err := os.ReadFile(uiPath)
	if err != nil || string(repeated) != string(after) {
		t.Fatalf("local rerender changed: %v", err)
	}
	archive := filepath.Join(t.TempDir(), "dist")
	if err := os.Rename(assetDir, archive); err != nil {
		t.Fatal(err)
	}
	if err := renderer.Render(ComponentRenderInput{renderAll: true, root: root}); err != nil {
		t.Fatal(err)
	}
	shared, err := os.ReadFile(uiPath)
	if err != nil || !strings.Contains(string(shared), "lighthouseui.ReadAsset") {
		t.Fatalf("archiving bundle did not select shared assets: %v", err)
	}
	ownerTest, err := os.ReadFile(ownerTestPath)
	if err != nil || string(ownerTest) != ownerTestSource {
		t.Fatalf("owner UI tests changed: %v", err)
	}

}

// TestLighthouseLocalBundleSelection rejects malformed bundles without selecting the stock dashboard.
func TestLighthouseLocalBundleSelection(t *testing.T) {
	for _, variant := range []string{"missing index", "index directory", "bundle file", "bundle symlink", "index symlink", "missing assets", "assets file", "assets symlink", "empty assets"} {
		t.Run(variant, func(t *testing.T) {
			root := t.TempDir()
			bundle := filepath.Join(root, "internal/lighthouse/ui/dist")
			if err := os.MkdirAll(filepath.Dir(bundle), 0o755); err != nil {
				t.Fatal(err)
			}
			switch variant {
			case "bundle file":
				writeProjectRendererTestFile(t, bundle, "malformed")
			case "bundle symlink":
				if err := os.Symlink(t.TempDir(), bundle); err != nil {
					t.Skipf("symlink unavailable: %v", err)
				}
			default:
				if err := os.MkdirAll(bundle, 0o755); err != nil {
					t.Fatal(err)
				}
				if variant == "index directory" {
					if err := os.Mkdir(filepath.Join(bundle, "index.html"), 0o755); err != nil {
						t.Fatal(err)
					}
				} else if variant == "index symlink" {
					target := filepath.Join(t.TempDir(), "index.html")
					writeProjectRendererTestFile(t, target, "<html>owner</html>")
					if err := os.Symlink(target, filepath.Join(bundle, "index.html")); err != nil {
						t.Skipf("symlink unavailable: %v", err)
					}
				}
			}
			if strings.Contains(variant, "assets") {
				writeProjectRendererTestFile(t, filepath.Join(bundle, "index.html"), "<html>owner</html>")
				if variant == "empty assets" {
					if err := os.Mkdir(filepath.Join(bundle, "assets"), 0o755); err != nil {
						t.Fatal(err)
					}
				} else if variant == "assets file" {
					writeProjectRendererTestFile(t, filepath.Join(bundle, "assets"), "malformed")
				} else if variant == "assets symlink" {
					if err := os.Symlink(t.TempDir(), filepath.Join(bundle, "assets")); err != nil {
						t.Skipf("symlink unavailable: %v", err)
					}
				}
			}
			workspace, err := resolveProjectRenderWorkspace(root)
			if err != nil {
				t.Fatal(err)
			}
			renderer := unitProjectRenderer(t)
			renderer.workspace = workspace
			if err := renderer.renderLighthouseUI(); err == nil {
				t.Fatal("malformed bundle selected stock assets")
			}
			if _, err := os.Stat(filepath.Join(root, "internal/lighthouse/ui.go")); !os.IsNotExist(err) {
				t.Fatalf("UI adapter was written: %v", err)
			}
		})
	}
}
