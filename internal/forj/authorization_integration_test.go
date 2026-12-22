//go:build integration

package forj

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"goforj.dev/internal/testkit"
	"goforj.dev/project"
)

// TestAuthorizationProject exercises the pinned RBAC modules in a generated API and a separate worker App.
func TestAuthorizationProject(t *testing.T) {
	dir := t.TempDir()
	components := project.Components{CLI: true, WebAPI: true, Auth: true, Authorization: true, RBAC: true, DatabaseSQLite: true, Cache: true, Mail: true, Jobs: true, Scheduler: true}
	worker := project.Components{CLI: true, Authorization: true, RBAC: true, DatabaseSQLite: true, Cache: true, Jobs: true, Scheduler: true}
	request := testkit.RenderProjectRequest{
		Published: true,
		Config:    project.Config{ProjectName: "Portal", GoModuleName: "example.com/portal", Render: project.RenderConfig{Components: components}, Apps: map[string]project.AppConfig{"worker": {Components: worker}}},
	}
	testkit.RenderProjectWithForj(t, dir, request)
	forj := testkit.EnsureIntegrationForjBinary(t)
	run := authorizationRunner(t, dir)
	// The API and worker share a database. Each migration must have exactly one owner.
	if out := run(forj, "migrate"); strings.Count(out, "2026_12_20_000001_authorization") != 1 {
		t.Fatal(out)
	}
	if out := run(forj, "migrate"); !strings.Contains(out, "migrations complete (0)") {
		t.Fatal(out)
	}
	if out := run(forj, "route:list", "--json"); !strings.Contains(out, `"authenticated"`) || strings.Contains(out, "RequireDeclaration") {
		t.Fatal(out)
	}
	if out := run(forj, "worker", "--help"); !strings.Contains(out, "make:policy") {
		t.Fatalf("worker help is missing the policy maker: %s", out)
	}
	for _, action := range []string{"Created", "Unchanged"} {
		if out := run(forj, "make:policy", "articles:publish"); !strings.Contains(out, action) || !strings.Contains(out, "PublishPolicy") || !strings.Contains(out, "Denies") {
			t.Fatalf("unexpected policy maker output: %s", out)
		}
	}
	path := filepath.Join(dir, "app", "authorization_http.go")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	testGeneratedRouteAccess(t, dir, path, string(data), run)
	if out := run(forj, "route:list", "--json"); !strings.Contains(out, `"permission:hello:read"`) {
		t.Fatalf("missing permission on the sample route: %s", out)
	}
	for _, name := range []string{"operations_test.go", "portal_test.go", "enroll_test.go", "routes_test.go"} {
		data, err := os.ReadFile(filepath.Join("testdata", "authorization", name+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(dir, "internal", "testing", "app", name)
		if name == "routes_test.go" {
			target = filepath.Join(dir, "app", name)
		}
		if err := os.WriteFile(target, data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	editor, err := os.ReadFile(filepath.Join("testdata", "authorization", "editor_routes.go.txt"))
	if err != nil {
		t.Fatal(err)
	}
	imports, provider, ok := strings.Cut(string(data), "// AuthorizeRoutes ")
	_, helpers, end := strings.Cut(provider, "// ProtectRoutes ")
	if !ok || !end {
		t.Fatal("cannot locate the generated AuthorizeRoutes provider")
	}
	if err := os.WriteFile(path, []byte(imports+string(editor)+"\n// ProtectRoutes "+helpers), 0644); err != nil {
		t.Fatal(err)
	}
	controller := filepath.Join(dir, "internal", "hello", "editor.go")
	mounts := filepath.Join(dir, "app", "routes.go")
	data, err = os.ReadFile(mounts)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mounts, []byte(strings.Replace(string(data), "declared.Mount(helloController.Routes())", "declared.Mount(helloController.Routes())\n declared.Mount(helloController.EditorRoutes())", 1)), 0644); err != nil {
		t.Fatal(err)
	}
	code, err := os.ReadFile(filepath.Join("testdata", "authorization", "editor.go.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(controller, code, 0644); err != nil {
		t.Fatal(err)
	}
	run("gofmt", "-w", path, controller, mounts)
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	run("go", "mod", "edit", "-require=github.com/goforj/auth/ormauth@v0.0.0-20261220070224-f9a6d6803e32")
	run("go", "mod", "tidy")
	run(forj, "render")
	current, err := os.ReadFile(path)
	if err != nil || string(original) != string(current) {
		t.Fatalf("render changed application policy: %v", err)
	}
	if out := run(forj, "route:list", "--json"); !strings.Contains(out, `"permission:publish"`) || !strings.Contains(out, `"permission:hello:read"`) {
		t.Fatal(out)
	}
	assertPublishedModules(t, run)
	run("go", "test", "-count=1", "./...")
	t.Log(run("go", "test", "-run", "^$", "-bench", "BenchmarkPortal", "-benchmem", "-benchtime=500x", "./internal/testing/app"))
}

// testGeneratedRouteAccess exercises the stock resolver before the editor customizes it.
func testGeneratedRouteAccess(t *testing.T, dir, path, source string, run func(string, ...string) string) {
	t.Helper()
	test, err := os.ReadFile(filepath.Join("testdata", "authorization", "route_access_test.go.txt"))
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "internal", "testing", "app", "route_access_test.go")
	if err := os.WriteFile(target, test, 0644); err != nil {
		t.Fatal(err)
	}
	t.Log(run("go", "test", "-v", "-count=1", "-run", "^TestAuthenticatedRoute$", "./internal/testing/app"))
	const original = `"GET /api/v1/hello": grants.Authenticated()`
	const guarded = `"GET /api/v1/hello": grants.Require("hello:read")`
	if strings.Count(source, original) != 1 {
		t.Fatalf("expected one generated rule %s", original)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(source, original, guarded, 1)), 0644); err != nil {
		t.Fatal(err)
	}
	t.Log(run("go", "test", "-v", "-count=1", "-run", "^TestPermissionRoute$", "./internal/testing/app"))
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
}

// authorizationRunner keeps child commands inside the generated Project and its integration environment.
func authorizationRunner(t *testing.T, dir string) func(string, ...string) string {
	return func(program string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), program, args...)
		cmd.Dir = dir
		cmd.Env = testkit.IntegrationProcessEnv(t, nil)
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", program, args, err, output)
		}
		return string(output)
	}
}

// TestAuthorizationLoading exercises the Project-owned cache configuration without Auth or the Cache component.
func TestAuthorizationLoading(t *testing.T) {
	dir := t.TempDir()
	testkit.RenderProjectWithForj(t, dir, testkit.RenderProjectRequest{
		Published: true,
		Config: project.Config{ProjectName: "Reader", GoModuleName: "example.com/reader", Render: project.RenderConfig{
			Components: project.Components{CLI: true, WebAPI: true, Authorization: true, RBAC: true, DatabaseSQLite: true},
		}},
	})
	run := authorizationRunner(t, dir)
	forj := testkit.EnsureIntegrationForjBinary(t)
	path := filepath.Join(dir, "app", "rbac.go")
	provider, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(provider), "rbac.PerUser,") != 1 || !strings.Contains(string(provider), "cache.NewMemoryStore(ctx)") || strings.Contains(string(provider), "SingleWriter:") {
		t.Fatalf("unexpected provider defaults:\n%s", provider)
	}
	test, err := os.ReadFile(filepath.Join("testdata", "authorization", "loading_test.go.txt"))
	if err != nil {
		t.Fatal(err)
	}
	testPath := filepath.Join(dir, "app", "loading_test.go")
	for _, tc := range []struct {
		name         string
		mode         string
		singleWriter bool
	}{
		{"Default", "PerUser", false},
		{"CheckedPerScope", "PerScope", false},
		{"CheckedOnStartup", "OnStartup", false},
		{"PerUser", "PerUser", true},
		{"PerScope", "PerScope", true},
		{"OnStartup", "OnStartup", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := authorizationRunner(t, dir)
			cfg := "rbac." + tc.mode + ","
			if tc.singleWriter {
				cfg += "\nSingleWriter: true,"
			}
			if tc.mode == "OnStartup" {
				cfg += "\nScopes: []string{\"north\"},"
			}
			edited := strings.Replace(string(provider), "rbac.PerUser,", cfg, 1)
			if err := os.WriteFile(path, []byte(edited), 0644); err != nil {
				t.Fatal(err)
			}
			fixture := strings.Replace(string(test), "const mode = rbac.PerUser", "const mode = rbac."+tc.mode, 1)
			if tc.singleWriter {
				fixture = strings.Replace(fixture, "const singleWriter = false", "const singleWriter = true", 1)
			}
			if err := os.WriteFile(testPath, []byte(fixture), 0644); err != nil {
				t.Fatal(err)
			}
			run("gofmt", "-w", path, testPath)
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			run(forj, "render")
			if after, err := os.ReadFile(path); err != nil || string(before) != string(after) {
				t.Fatalf("custom loading mode changed on render: %v", err)
			}
			t.Log(run("go", "test", "-count=1", "-v", "-run", "^Test(WarmMembership|RolePersistence)$", "./app"))
		})
	}
	assertPublishedModules(t, run)
}

// assertPublishedModules ensures cache integration works without the developer's sibling checkouts.
func assertPublishedModules(t *testing.T, run func(string, ...string) string) {
	t.Helper()
	if out := run("go", "list", "-m", "-f", "{{if .Replace}}{{.Path}}{{end}}", "all"); strings.TrimSpace(out) != "" {
		t.Fatalf("unexpected replacements: %s", out)
	}
}
