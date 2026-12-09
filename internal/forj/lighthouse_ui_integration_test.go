//go:build integration

package forj

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/goforj/goforj/internal/testkit"
	"github.com/goforj/goforj/project"
)

// TestLighthouseUIBundleIntegration verifies stock and Project-owned bundles in a full rendered composition.
func TestLighthouseUIBundleIntegration(t *testing.T) {
	root := t.TempDir()
	request := testkit.RenderProjectRequest{Config: project.Config{
		ProjectName: "Lighthouse UI Contract", GoModuleName: "example.com/lighthouse-ui-contract",
		Render: project.RenderConfig{Components: project.Components{
			CLI: true, WebAPI: true, WebUI: true, Auth: true, OAuth: true,
			Metrics: true, Observability: true, Grafana: true, Docker: true,
			DatabaseSQLite: true, Cache: true, Storage: true, Events: true,
			Jobs: true, Scheduler: true, Mail: true, Feature: true, Notification: true, Search: true,
		}},
	}}
	render := func() {
		t.Helper()
		testkit.RenderProjectWithForj(t, root, request)
	}
	verify := func() {
		t.Helper()
		for _, args := range [][]string{{"build", "./..."}, {"test", "./internal/lighthouse", "-count=1"}} {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			command := exec.CommandContext(ctx, "go", args...)
			command.Dir = root
			command.Env = testkit.BuildEnv()
			output, err := command.CombinedOutput()
			cancel()
			if err != nil {
				t.Fatalf("go %v: %v\n%s", args, err, output)
			}
		}
	}
	read := func(name string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	write := func(name, source string) {
		t.Helper()
		writeProjectRendererTestFile(t, filepath.Join(root, name), source)
	}
	render()
	const adapter = "internal/lighthouse/ui.go"
	const ownerTest = "internal/lighthouse/ui_test.go"
	if _, err := os.Stat(filepath.Join(root, ownerTest)); !os.IsNotExist(err) {
		t.Fatalf("framework overwrote owner test path: %v", err)
	}
	const server = "internal/lighthouse/server.go"
	if _, err := os.Stat(filepath.Join(root, adapter)); !os.IsNotExist(err) {
		t.Fatal("fresh Project received a UI adapter")
	}
	if !strings.Contains(read(server), "lighthouseui.Mount(group)") {
		t.Fatal("missing stock mount")
	}
	fixture, err := os.ReadFile(filepath.Join("testdata", "lighthouse-ui", "ui_contract_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	write("internal/lighthouse/framework_ui_contract_test.go", string(fixture))
	verify()
	bundleFiles := map[string]string{
		"index.html":                `<html><head><script src='/lighthouse/assets/owner.js'></script><link rel="preload" href="/lighthouse/assets/owner.woff2"></head><body>owner-dashboard-marker</body></html>`,
		"assets/owner.js":           "window.ownerDashboard = true;",
		"assets/owner.woff2":        "owner font bytes",
		"assets/nested/private.txt": "not an asset route",
		"assets/nested/.private":    "not a hidden asset route",
	}
	for name, body := range bundleFiles {
		write("internal/lighthouse/ui/dist/"+name, body)
	}
	customSource := "package lighthouse\n\n// ownerDashboardMarker belongs to the application.\nconst ownerDashboardMarker = \"owner-dashboard-marker\"\n"
	write("internal/lighthouse/ui_custom.go", customSource)
	render()
	ownerSource := "package lighthouse\n\n// Owner test helpers keep the byte-oriented signature across both bundles.\nvar _ func(string) ([]byte, error) = readAsset\n"
	write(ownerTest, ownerSource)
	local := read(adapter)
	if !strings.Contains(local, "go:embed ui/dist/* ui/dist/assets/*") || !strings.Contains(read(server), "uiAssets.Mount(group)") {
		t.Fatal("legacy dashboard switched to shared assets")
	}
	verify()
	render()
	if read(adapter) != local || read(ownerTest) != ownerSource || read("internal/lighthouse/ui_custom.go") != customSource {
		t.Fatal("rerender changed owner code or the local adapter")
	}
	for name, body := range bundleFiles {
		if read("internal/lighthouse/ui/dist/"+name) != body {
			t.Fatalf("owner bundle changed: %s", name)
		}
	}
	archive := t.TempDir()
	if err := os.Rename(filepath.Join(root, "internal/lighthouse/ui/dist"), filepath.Join(archive, "dist")); err != nil {
		t.Fatal(err)
	}
	render()
	verify()
	if !strings.Contains(read(adapter), "lighthouseui.ReadAsset") || !strings.Contains(read(server), "lighthouseui.Mount(group)") || read(ownerTest) != ownerSource || read("internal/lighthouse/ui_custom.go") != customSource {
		t.Fatal("retirement changed owner files or failed to select shared assets")
	}
	render()
	if !strings.Contains(read(adapter), "lighthouseui.ReadAsset") || !strings.Contains(read(server), "lighthouseui.Mount(group)") {
		t.Fatal("shared rerender changed the adapter")
	}
	if _, err := os.Stat(filepath.Join(root, "internal/lighthouse/ui/dist")); !os.IsNotExist(err) {
		t.Fatalf("retired bundle returned: %v", err)
	}
}
