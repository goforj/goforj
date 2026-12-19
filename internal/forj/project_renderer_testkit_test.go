package forj

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"goforj.dev/internal/coredeps"
	"goforj.dev/internal/forj/makeapp"
	"goforj.dev/project"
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
				"frontend":        {Components: project.Components{CLI: true}},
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
	if _, err := os.Stat(filepath.Join(root, legacyTestHTTPDir)); !os.IsNotExist(err) {
		t.Fatalf("App-specific render touched the shared test client: %v", err)
	}
	path := filepath.Join(root, "internal", "testing", customer.Name, "app_generated.go")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"package customerportalapp", "app/customer-portal/wire", "wire.AssembleTestHTTP", "goforj.dev/testing/testhttp"} {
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
	renderer.config.Apps[customer.Name] = project.AppConfig{Components: project.Components{Scheduler: true}}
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
	if _, err := os.Stat(filepath.Join(root, legacyTestHTTPDir)); !os.IsNotExist(err) {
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
		name      string
		source    string
		content   []byte
		companion string
		shared    bool
	}{
		{name: "fresh", shared: true},
		{name: "legacy", content: legacy},
		{name: "edited legacy", content: append(bytes.Clone(legacy), []byte("\n// Owner customization.\n")...)},
		{name: "owner", content: []byte("package testhttp\n"), shared: true},
		{name: "renamed legacy", source: "custom_client.go", content: legacy},
		{name: "renamed response", source: "custom_response.go", content: []byte("package testhttp\n\ntype Response struct{}\n"), shared: true},
		{name: "generator marker", content: []byte("package main\n\nfunc New() {}\n"), shared: true},
		{name: "renamed generator", source: "generate.go", content: []byte("package main\n\nfunc New() {}\n"), shared: true},
		{name: "platform API", source: "custom_windows.go", content: []byte("package testhttp\n\ntype Client struct{}\nfunc New() *Client { return nil }\n")},
		{name: "split API", source: "custom_client.go", content: []byte("package testhttp\n\ntype Client struct{}\n"), companion: "package testhttp\n\nfunc New() *Client { return nil }\n"},
		{name: "forwarded API", source: "custom.go", content: []byte("package testhttp\nimport shared \"goforj.dev/testing/testhttp\"\ntype Client = shared.Client\nvar New = shared.New\n")},
		{name: "constructor method", content: []byte("package testhttp\n\ntype Client struct{}\nfunc (*Client) New() {}\n"), shared: true},
		{name: "client only", content: []byte("package testhttp\n\ntype Client struct{}\n"), shared: true},
		{name: "constructor only", content: []byte("package testhttp\n\nfunc New() {}\n"), shared: true},
		{name: "response only", content: []byte("package testhttp\n\ntype Response struct{}\n"), shared: true},
		{name: "unrelated production", source: "custom.go", content: []byte("package testhttp\n\nconst OwnerTitle = \"owner\"\n"), shared: true},
		{name: "tests only", source: "client_test.go", content: []byte("package testhttp\n\ntype Client struct{}\nfunc New() *Client { return nil }\n"), shared: true},
		{name: "ignored filename", source: "_client.go", content: []byte("package testhttp\n\ntype Client struct{}\nfunc New() *Client { return nil }\n"), shared: true},
		{name: "invalid ignored marker", content: []byte("//go:build ignore\n\nnot a Go source\n"), shared: true},
		{name: "ignored marker", content: []byte("//go:build ignore\n\npackage testhttp\n\ntype Client struct{}\nfunc New() *Client { return nil }\n"), shared: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			source := test.source
			if source == "" {
				source = "client.go"
			}
			path := filepath.Join(root, "internal/testhttp", source)
			if test.content != nil {
				writeProjectRendererTestFile(t, path, string(test.content))
			}
			companion := filepath.Join(root, "internal/testhttp/constructor.go")
			if test.companion != "" {
				writeProjectRendererTestFile(t, companion, test.companion)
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
				want := "goforj.dev/testing/testhttp"
				if !test.shared {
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
			if test.companion != "" {
				data, err := os.ReadFile(companion)
				if err != nil || string(data) != test.companion {
					t.Fatalf("render or retirement changed companion client source: %v", err)
				}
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

// TestAppTestkitRejectsMalformedLocalClientBeforeWrites keeps both render entry points from replacing custom client behavior.
func TestAppTestkitRejectsMalformedLocalClientBeforeWrites(t *testing.T) {
	for _, mode := range []string{"full", "incremental", "components"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			components := project.Components{CLI: true, WebAPI: true}
			config := &project.Config{ProjectName: "Local client", GoModuleName: "example.com/testkit", Render: project.RenderConfig{Components: components}}
			if err := writeProjectConfig(".goforj.yml", config); err != nil {
				t.Fatal(err)
			}
			writeProjectRendererTestFile(t, "internal/testhttp/custom.go", "package testhttp\n\ntype Client struct{}\n")
			writeProjectRendererTestFile(t, "internal/testhttp/owner.go", "package testhttp\n\nfunc New(\n")
			before := openAPIUpgradeSnapshot(t, root)
			renderer := unitProjectRenderer(t)
			renderer.config = config
			renderer.workspace = projectRenderWorkspace{root: root}
			preflightErr := renderer.validateAppTestkitDestinations([]project.App{project.DefaultApp()})
			if preflightErr == nil || !strings.Contains(preflightErr.Error(), "inspect local HTTP client") {
				t.Fatalf("expected client preflight error, got %v", preflightErr)
			}
			var err error
			switch mode {
			case "full":
				err = renderer.Render(ComponentRenderInput{renderAll: true})
			case "incremental":
				err = renderer.RenderAppOnly(project.DefaultNamedApp("reports"), makeapp.RenderOptions{Components: components, SkipWire: true})
			case "components":
				err = renderer.Render(ComponentRenderInput{components: components})
			}
			if err == nil || !strings.Contains(filepath.ToSlash(err.Error()), "internal/testhttp/owner.go") {
				t.Fatalf("expected local source error, got %v", err)
			}
			if !reflect.DeepEqual(before, openAPIUpgradeSnapshot(t, root)) {
				t.Fatal("malformed local client render changed the Project")
			}
		})
	}
}

// TestUnsupportedAppTestkitSkipsLocalClientInspection avoids inspecting unrelated local source when no facade is generated.
func TestUnsupportedAppTestkitSkipsLocalClientInspection(t *testing.T) {
	root := t.TempDir()
	writeProjectRendererTestFile(t, filepath.Join(root, "internal/testhttp/client.go"), "package testhttp\nfunc New(\n")
	renderer := &ProjectRenderer{workspace: projectRenderWorkspace{root: root}, config: &project.Config{Render: project.RenderConfig{Components: project.Components{CLI: true}}}}
	if err := renderer.validateAppTestkitDestinations([]project.App{project.DefaultApp()}); err != nil {
		t.Fatalf("unsupported App inspected unused client: %v", err)
	}
}

// TestLegacyClientMarkerDirectoryDoesNotSelectLocalImport rejects a directory masquerading as the original source file.
func TestLegacyClientMarkerDirectoryDoesNotSelectLocalImport(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "internal/testhttp/client.go"), 0o755); err != nil {
		t.Fatal(err)
	}
	workspace := projectRenderWorkspace{root: root}
	local, err := workspace.legacyTestHTTPClient()
	if err != nil || local {
		t.Fatalf("directory marker selected local import: %t, %v", local, err)
	}
}

// TestHTTPClientLookupBelongsToFacadeTemplate avoids parsing local source for unrelated generated artifacts.
func TestHTTPClientLookupBelongsToFacadeTemplate(t *testing.T) {
	root := t.TempDir()
	writeProjectRendererTestFile(t, filepath.Join(root, "internal/testhttp/client.go"), "package testhttp\nfunc New(\n")
	config := &project.Config{GoModuleName: "example.com/test", Render: project.RenderConfig{Components: project.Components{WebAPI: true}}}
	renderer := &ProjectRenderer{workspace: projectRenderWorkspace{root: root}, config: config, stats: &renderStats{}}
	data := renderer.workspace.templateDataForApp(config, project.DefaultApp())
	if data.LegacyTestHTTPClient {
		t.Fatal("global template projection inspected local client")
	}
	if _, err := renderer.prepareTemplateData("testing/health_generated_test.go.tmpl", data); err != nil {
		t.Fatalf("unrelated template inspected local client: %v", err)
	}
	if err := renderer.renderTemplateFile("internal/testing/app/app_generated.go", "testing/app.go.tmpl", data); err == nil || !strings.Contains(err.Error(), "prepare HTTP test facade") {
		t.Fatalf("facade did not propagate source error: %v", err)
	}
	assertProjectRendererTestFileMissing(t, filepath.Join(root, "internal/testing/app/app_generated.go"))
}

// TestAppTestkitRetirementStopsBeforeWrites protects existing tests even when their build tags are inactive.
func TestAppTestkitRetirementStopsBeforeWrites(t *testing.T) {
	for _, test := range []struct {
		path, source string
	}{
		{"internal/consumer/jobs_test.go", "//go:build integration\n\npackage consumer_test\nimport helper \"example.com/mini/internal/testing/app\"\n"},
		{"internal/testing/app/local_test.go", "package app\nfunc setup() *App { return nil }\n"},
		{"internal/testing/app/setup.go", "package app\nvar start = New\n"},
		{"internal/testing/app/clock_test.go", "//go:build integration\n\npackage app\nvar start = NewWithClock\n"},
		{"internal/testing/app/account_test.go", "package app\nvar account User\n"},
		{"internal/testing/app/disk_test.go", "package app\nvar disk Disk\n"},
	} {
		t.Run(test.path, func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			components := project.Components{CLI: true, DatabaseSQLite: true, Cache: true}

			config := &project.Config{ProjectName: "Mini", GoModuleName: "example.com/mini", Render: project.RenderConfig{Components: components}}
			if err := writeProjectConfig(".goforj.yml", config); err != nil {
				t.Fatal(err)
			}
			writeProjectRendererTestFile(t, "internal/testing/app/app_generated.go", `// Code generated by GoForj CLI. DO NOT EDIT.
package app

type App struct{}
type User struct{}
type Disk = struct{}
func New() *App { return nil }
func NewWithClock() *App { return nil }
`)
			writeProjectRendererTestFile(t, test.path, test.source)
			before := openAPIUpgradeSnapshot(t, root)
			err := unitProjectRenderer(t).Render(ComponentRenderInput{renderAll: true})
			wants := []string{test.path + ":", "internal/testing/app", "web_api disabled", "Restore"}
			if strings.HasSuffix(test.path, "clock_test.go") {
				wants = append(wants, "app.NewWithClock", "clock_test.go:4")
			}
			for _, want := range wants {
				if err == nil || !strings.Contains(filepath.ToSlash(err.Error()), want) {
					t.Fatalf("expected %q, got %v", want, err)
				}
			}
			if !reflect.DeepEqual(before, openAPIUpgradeSnapshot(t, root)) {
				t.Fatal("testkit rejection modified project files")
			}
		})
	}
}

// TestAppTestkitRetirementScopes checks named App removal without blocking on unrelated tests.
func TestAppTestkitRetirementScopes(t *testing.T) {
	root := t.TempDir()
	renderer := &ProjectRenderer{workspace: projectRenderWorkspace{root: root}, config: &project.Config{GoModuleName: "example.com/mini"}}
	app := project.AppForName("customer-portal")
	const dir = "internal/testing/customer-portal/"
	const header = "// Code generated by GoForj CLI. DO NOT EDIT.\n"
	const consumer = "package customerportalapp_test\nimport \"example.com/mini/internal/testing/customer-portal\"\n"
	write := func(path, data string) { t.Helper(); writeProjectRendererTestFile(t, filepath.Join(root, path), data) }
	write(dir+"app_generated.go", header+"package customerportalapp\ntype App struct{}\nfunc New() *App { return nil }\n")
	write(dir+"owner.go", "package customerportalapp\ntype User struct{}\n")
	write(dir+"fixture_test.go", "package customerportalapp\nvar fixture User\nvar sample = struct{ App string }{App: \"demo\"}\n")
	write(dir+"health_generated_test.go", header+consumer)
	write(dir+"local_test.go", "package customerportalapp\nfunc local(){New := 1; _ = New}\n")
	write("internal/other_test.go", "package internal_test\nimport \"example.com/mini/internal/testing/app\"\n")
	write("testdata/example.go", consumer)
	write("node_modules/example.go", consumer)
	if err := renderer.validateAppTestkitDestinations([]project.App{app}); err != nil {
		t.Fatal(err)
	}
	write(dir+"health_generated_test.go", consumer)
	for _, err := range []error{renderer.validateAppTestkitDestinations([]project.App{app}), renderer.validateRemoveAppTransition(app)} {
		if err == nil || !strings.Contains(err.Error(), dir+"health_generated_test.go") {
			t.Fatalf("missed owner test: %v", err)
		}
	}
	write(dir+"app_generated.go", "package customerportalapp\n")
	if err := renderer.validateAppTestkitDestinations([]project.App{app}); err != nil {
		t.Fatal(err)
	}
}

// TestAppTestkitRetirementInspectionFailure prevents cleanup when the renderer cannot establish ownership.
func TestAppTestkitRetirementInspectionFailure(t *testing.T) {
	root := t.TempDir()
	renderer := &ProjectRenderer{workspace: projectRenderWorkspace{root: root}, config: &project.Config{GoModuleName: "example.com/mini"}}
	path := filepath.Join(root, "internal/testing/app/app_generated.go")
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	apps := []project.App{project.DefaultApp()}
	if err := renderer.validateAppTestkitDestinations(apps); err == nil || !strings.Contains(err.Error(), "app_generated.go") {
		t.Fatalf("expected unreadable helper diagnostic, got %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	writeProjectRendererTestFile(t, path, "// Code generated by GoForj CLI. DO NOT EDIT.\npackage app\nfunc New(\n")
	if err := renderer.validateAppTestkitDestinations(apps); err == nil || !strings.Contains(err.Error(), "app_generated.go") {
		t.Fatalf("expected malformed generated helper diagnostic, got %v", err)
	}
	writeProjectRendererTestFile(t, path, "// Code generated by GoForj CLI. DO NOT EDIT.\npackage app\n")
	writeProjectRendererTestFile(t, filepath.Join(root, "broken_test.go"), "package consumer\nimport (\n")
	if err := renderer.validateAppTestkitDestinations(apps); err == nil || !strings.Contains(err.Error(), "broken_test.go") {
		t.Fatalf("expected import diagnostic, got %v", err)
	}
}

// TestAppTestkitRemovalConsumers distinguishes tests removed with the App from tests that survive.
func TestAppTestkitRemovalConsumers(t *testing.T) {
	root := t.TempDir()
	renderer := &ProjectRenderer{workspace: projectRenderWorkspace{root: root}, config: &project.Config{GoModuleName: "example.com/mini"}}
	app := project.AppForName("reports")
	writeProjectRendererTestFile(t, filepath.Join(root, "internal/testing/reports/app_generated.go"), "// Code generated by GoForj CLI. DO NOT EDIT.\npackage reportsapp\n")
	const consumer = "package reportsapp_test\nimport \"example.com/mini/internal/testing/reports\"\n"
	writeProjectRendererTestFile(t, filepath.Join(root, "app/reports/routes_test.go"), consumer)
	if err := renderer.validateRemoveAppTransition(app); err != nil {
		t.Fatalf("test would be removed with the App: %v", err)
	}
	if err := renderer.validateAppTestkitDestinations([]project.App{app}); err == nil || !strings.Contains(err.Error(), "app/reports/routes_test.go") {
		t.Fatalf("ordinary render would retain this test: %v", err)
	}
	writeProjectRendererTestFile(t, filepath.Join(root, "app/reports-admin/routes_test.go"), consumer)
	if err := renderer.validateRemoveAppTransition(app); err == nil || !strings.Contains(err.Error(), "app/reports-admin/routes_test.go") {
		t.Fatalf("missed surviving sibling test: %v", err)
	}
}

// TestAppTestkitCacheUpgradeInspection protects the existing Project when Cache sources cannot be parsed.
func TestAppTestkitCacheUpgradeInspection(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	components := project.Components{CLI: true, WebAPI: true, Cache: true}
	config := &project.Config{ProjectName: "Mini", GoModuleName: "example.com/mini", Render: project.RenderConfig{Components: components}}
	if err := writeProjectConfig(".goforj.yml", config); err != nil {
		t.Fatal(err)
	}
	writeProjectRendererTestFile(t, "internal/resources/caches/accessors_gen.go", "package caches\nfunc NewIsolatedManager(\n")
	before := openAPIUpgradeSnapshot(t, root)
	err := unitProjectRenderer(t).RenderAppOnly(project.AppForName("reports"), makeapp.RenderOptions{Components: components, SkipWire: true})
	if err == nil || !strings.Contains(err.Error(), "inspect caches test providers") {
		t.Fatalf("expected Cache inspection diagnostic, got %v", err)
	}
	if !reflect.DeepEqual(before, openAPIUpgradeSnapshot(t, root)) {
		t.Fatal("failed Cache inspection changed project files")
	}
}

// TestAppTestkitResourceCatalog requires an isolation decision for every resource and accepts unrelated components.
func TestAppTestkitResourceCatalog(t *testing.T) {
	for _, def := range project.ResourceCatalog() {
		if resourceBindings[def.Key].Field == "" {
			t.Errorf("%s has no test provider", def.Key)
		}
	}
	for _, def := range project.ComponentCatalog() {
		components := project.Components{WebAPI: true}
		components.SetEnabled(def.Key, true)
		config := &project.Config{Render: project.RenderConfig{Components: components}}
		if !supportsAppTestkit(config, project.DefaultApp()) {
			t.Errorf("%s retired the HTTP test helper", def.Key)
		}
	}
}

// TestDatabaseTestkitOwnership protects service fixtures independently of HTTP composition.
func TestDatabaseTestkitOwnership(t *testing.T) {
	root := t.TempDir()
	app := project.DefaultApp()
	components := project.Components{CLI: true, DatabaseSQLite: true}
	config := &project.Config{GoModuleName: "example.com/desk", Render: project.RenderConfig{Components: components}}
	r := &ProjectRenderer{workspace: projectRenderWorkspace{root: root}, config: config, stats: &renderStats{}}
	apps := []project.App{app}
	r.resources.plan = defaultResourcePlanForTest(t, components)
	path := filepath.Join(root, databaseTestkitMapping(app).dest)
	writeProjectRendererTestFile(t, path, "package testdb\n")
	if err := r.validateAppTestkitDestinations(apps); err == nil {
		t.Fatal("accepted a collision with owner source")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := r.renderAppTestkit(app); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(data, []byte("func New(t testing.TB) orm.DB")) || bytes.Contains(data, []byte("/wire")) {
		t.Fatalf("service test helper: %v\n%s", err, data)
	}
	config.Render.Components.DatabaseSQLite = false
	for _, tc := range []struct{ path, source string }{
		{"internal/domain/db_test.go", "package domain\nimport \"example.com/desk/internal/testing/app/testdb\"\n"},
		{"internal/testing/app/testdb/user_test.go", "package testdb\nvar use = Connections\n"},
	} {
		file := filepath.Join(root, tc.path)
		writeProjectRendererTestFile(t, file, tc.source)
		if err := r.validateAppTestkitDestinations(apps); err == nil || !strings.Contains(err.Error(), "testdb") {
			t.Fatalf("missed %q: %v", tc.path, err)
		}
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.validateAppTestkitDestinations(apps); err != nil {
		t.Fatal(err)
	}
	if err := r.renderAppTestkit(app); err != nil {
		t.Fatal(err)
	}
	assertProjectRendererTestFileMissing(t, path)
}

// TestAppProviderRefresh checks the providers consumed by each incremental App render.
func TestAppProviderRefresh(t *testing.T) {
	cli := project.Components{CLI: true}
	db := project.Components{CLI: true, DatabaseSQLite: true}
	jobs := project.Components{WebAPI: true, Jobs: true}
	flags := project.Components{WebAPI: true, Feature: true}
	auth := project.Components{WebAPI: true, Auth: true, DatabaseSQLite: true}
	for _, tc := range []struct {
		name         string
		components   project.Components
		file, source string
		refresh      bool
		diagnostic   string
	}{
		{"CLI without test providers", cli, "", "", false, ""},
		{"current service database", db, "", "", false, ""},
		{"missing service database", db, "resources/database", "", true, ""},
		{"current features", flags, "", "", false, ""},
		{"old features", flags, "resources/features", "func NewIsolatedManager() {}", true, ""},
		{"current queues", jobs, "", "", false, ""},
		{"old queues", jobs, "resources/queues", "func NewIsolatedManager() {}", true, ""},
		{"current auth", auth, "", "", false, ""},
		{"old auth", auth, "auth", "func NewService() {}", true, ""},
		{"invalid auth", auth, "auth", "func NewService(", false, "inspect auth test providers"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			config := &project.Config{Render: project.RenderConfig{Components: tc.components}}
			r := &ProjectRenderer{config: config, workspace: projectRenderWorkspace{root: root}}
			packages := map[string]string{
				"auth":               "func NewIsolatedService() {}",
				"resources/database": "func NewIsolatedSQLiteConnections() {}",
				"resources/queues":   "func NewRecordingManager() {}",
				"resources/features": "func NewTestManager() {}",
				"resources/caches":   "func NewIsolatedManager() {}",
				"resources/mail":     "func NewIsolatedManager() {}",
			}
			if tc.file != "" {
				packages[tc.file] = tc.source
			}
			for dir, source := range packages {
				writeProjectRendererTestFile(t, filepath.Join(root, "internal", dir, "providers.go"), "package "+filepath.Base(dir)+"\n"+source)
			}
			got, err := r.requiresAppProviderRefresh(project.DefaultApp())
			if tc.diagnostic != "" {
				if err == nil || !strings.Contains(err.Error(), tc.diagnostic) {
					t.Fatalf("expected %q, got %v", tc.diagnostic, err)
				}
			} else if err != nil || got != tc.refresh {
				t.Fatalf("refresh = %t, want %t, err = %v", got, tc.refresh, err)
			}
		})
	}
}

// TestMakeAppRefreshesRuntimeClock covers incremental CLI generation when the
// existing runtime predates the clock required by the new App's provider set.
func TestMakeAppRefreshesRuntimeClock(t *testing.T) {
	components := project.Components{CLI: true}
	usePrimitiveRendererRoot(t)
	config := &project.Config{
		ProjectName:  "Desk",
		GoModuleName: "example.com/desk",
		Render:       project.RenderConfig{Components: components},
	}
	if err := writeProjectConfig(".goforj.yml", config); err != nil {
		t.Fatal(err)
	}
	writePrimitiveRendererFile(t, "go.mod", "module example.com/desk\n\nrequire goforj.dev "+coredeps.FrameworkModuleMinimum+"\n")
	renderer := unitProjectRenderer(t)
	const path = "internal/runtime/runtime.go"
	writePrimitiveRendererFile(t, path, "package runtime\n\ntype RuntimeIdentity struct{}\n")
	if err := renderer.RenderAppOnly(project.DefaultNamedApp("reports"), makeapp.RenderOptions{
		Components: components, SkipWire: true,
	}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readPrimitiveRendererFile(t, path), "func NewClock() Clock") {
		t.Fatal("shared runtime did not gain a clock")
	}
	if !strings.Contains(readPrimitiveRendererFile(t, "app/reports/wire/inject_managers.go"), "runtime.NewClock") {
		t.Fatal("reports provider set did not include the clock")
	}
}
