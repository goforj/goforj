package forj

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/goforj/goforj/internal/forj/makeapp"
	"github.com/goforj/goforj/project"
)

// TestRenderAppTestkitPreservesOwnerFiles proves App-local generation and cleanup across component changes.
func TestRenderAppTestkitPreservesOwnerFiles(t *testing.T) {
	root := t.TempDir()
	renderer := &ProjectRenderer{
		workspace: projectRenderWorkspace{root: root},
		config: &project.Config{
			GoModuleName: "example.com/test",
			Render:       project.RenderConfig{Components: project.Components{WebAPI: true}},
			Apps: map[string]project.AppConfig{
				"customer-portal": {Components: project.Components{WebAPI: true}},
				"frontend":        {Components: project.Components{WebAPI: true, WebUI: true}},
			},
		},
		stats: &renderStats{},
	}
	defaultApp := project.DefaultApp()
	customer := project.AppForName("customer-portal")
	frontend := project.AppForName("frontend")
	for _, app := range []project.App{defaultApp, customer, frontend} {
		if err := renderer.renderAppTestkit(app); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(testHTTPClientPath))); !os.IsNotExist(err) {
		t.Fatalf("App-specific render touched the shared test client: %v", err)
	}
	path := filepath.Join(root, "internal", "testing", customer.Name, "app_generated.go")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"package customerportalapp", "app/customer-portal/wire", "wire.AssembleTestHTTP", "github.com/goforj/goforj/testing/testhttp"} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("named App's test facade missing %q", want)
		}
	}
	for _, mapping := range appTestkitMappings(frontend) {
		if _, err := os.Stat(filepath.Join(root, mapping.dest)); !os.IsNotExist(err) {
			t.Fatalf("unsupported App generated %q: %v", mapping.dest, err)
		}
	}

	ownerFile := filepath.Join(filepath.Dir(path), "reports_test.go")
	if err := os.WriteFile(ownerFile, []byte("package customerportalapp_test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	renderer.config.Apps[customer.Name] = project.AppConfig{Components: project.Components{WebAPI: true, Scheduler: true}}
	if err := renderer.renderAppTestkit(customer); err != nil {
		t.Fatal(err)
	}
	for _, mapping := range appTestkitMappings(customer) {
		if _, err := os.Stat(filepath.Join(root, mapping.dest)); !os.IsNotExist(err) {
			t.Fatalf("retired source %q was retained: %v", mapping.dest, err)
		}
	}
	if _, err := os.Stat(ownerFile); err != nil {
		t.Fatalf("retained owner test: %v", err)
	}
	renderer.config.Render.Components = project.Components{CLI: true}
	if err := renderer.renderAppTestkit(defaultApp); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(testHTTPClientPath))); !os.IsNotExist(err) {
		t.Fatalf("unused shared test client was retained: %v", err)
	}
	const ownerSource = "package customerportalapp\n"
	if err := os.WriteFile(path, []byte(ownerSource), 0o600); err != nil {
		t.Fatal(err)
	}
	renderer.config.Apps[customer.Name] = project.AppConfig{Components: project.Components{WebAPI: true}}
	if err := renderer.validateAppTestkitDestinations([]project.App{customer}); err == nil || !strings.Contains(err.Error(), "already owned by the application") {
		t.Fatalf("expected testkit source collision, got %v", err)
	}
	data, err = os.ReadFile(path)
	if err != nil || string(data) != ownerSource {
		t.Fatalf("owner source changed after a collision: %q, %v", data, err)
	}
}

// TestAppTestkitCollisionLeavesProjectUntouched covers both render entry points before any files are published.
func TestAppTestkitCollisionLeavesProjectUntouched(t *testing.T) {
	for _, test := range []struct {
		name        string
		path        string
		incremental bool
	}{
		{name: "named App facade", path: "internal/testing/reports/app_generated.go"},
		{name: "incremental named App facade", path: "internal/testing/reports/app_generated.go", incremental: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			components := project.Components{CLI: true, WebAPI: true}
			config := &project.Config{
				ProjectName:  "Testkit ownership",
				GoModuleName: "example.com/testkit",
				Render:       project.RenderConfig{Components: components},
			}
			if !test.incremental {
				config.Apps = map[string]project.AppConfig{"reports": {Components: components}}
			}
			if err := writeProjectConfig(".goforj.yml", config); err != nil {
				t.Fatal(err)
			}
			path := filepath.FromSlash(test.path)
			writeProjectRendererTestFile(t, path, "package owner\n")
			before := openAPIUpgradeSnapshot(t, root)
			renderer := unitProjectRenderer(t)
			var err error
			if test.incremental {
				err = renderer.RenderAppOnly(project.DefaultNamedApp("reports"), makeapp.RenderOptions{Components: components, SkipWire: true})
			} else {
				err = renderer.Render(ComponentRenderInput{renderAll: true})
			}
			if err == nil || !strings.Contains(filepath.ToSlash(err.Error()), test.path) || !strings.Contains(err.Error(), "already owned") {
				t.Fatalf("expected a collision at %s, got %v", test.path, err)
			}
			if !reflect.DeepEqual(before, openAPIUpgradeSnapshot(t, root)) {
				t.Fatal("rejected testkit render modified the Project")
			}
		})
	}
}

// TestAppTestkitClientUpgrade preserves legacy packages and their facade imports across rerenders and retirement.
func TestAppTestkitClientUpgrade(t *testing.T) {
	legacy, err := os.ReadFile("testdata/app-testkit/legacy_client.go.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name    string
		content []byte
	}{
		{name: "fresh"},
		{name: "legacy", content: legacy},
		{name: "edited legacy", content: append(bytes.Clone(legacy), []byte("\n// Owner customization.\n")...)},
		{name: "owner", content: []byte("package testhttp\n")},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, filepath.FromSlash(testHTTPClientPath))
			if test.content != nil {
				writeProjectRendererTestFile(t, path, string(test.content))
			}
			renderer := &ProjectRenderer{
				workspace: projectRenderWorkspace{root: root},
				config:    &project.Config{GoModuleName: "example.com/test", Render: project.RenderConfig{Components: project.Components{WebAPI: true}}},
				stats:     &renderStats{},
			}
			app := project.DefaultApp()
			for range 2 {
				if err := renderer.validateAppTestkitDestinations([]project.App{app}); err != nil {
					t.Fatal(err)
				}
				if err := renderer.renderAppTestkit(app); err != nil {
					t.Fatal(err)
				}
				facade, err := os.ReadFile(filepath.Join(root, "internal/testing/app/app_generated.go"))
				if err != nil {
					t.Fatal(err)
				}
				want := "github.com/goforj/goforj/testing/testhttp"
				if test.content != nil {
					want = "example.com/test/internal/testhttp"
				}
				if !strings.Contains(string(facade), `"`+want+`"`) {
					t.Fatalf("facade did not import %s", want)
				}
			}
			renderer.config.Render.Components = project.Components{CLI: true}
			if _, err := renderer.removeAppTestkit(app); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if test.content == nil {
				if !os.IsNotExist(err) {
					t.Fatalf("fresh Project generated a legacy client: %v", err)
				}
			} else if err != nil || !bytes.Equal(data, test.content) {
				t.Fatalf("render or retirement changed legacy client: %v\n%s", err, data)
			}
		})
	}
}
