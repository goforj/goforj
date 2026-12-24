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
		Published:    true,
		EnvOverrides: fixtureBuildEnv(),
		Config:       project.Config{ProjectName: "Portal", GoModuleName: "example.com/portal", Render: project.RenderConfig{Components: components}, Apps: map[string]project.AppConfig{"worker": {Components: worker}}},
	}
	testkit.RenderProjectWithForj(t, dir, request)
	assertRenderedAuthContract(t, dir, components.OAuth)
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
	policy, err := os.ReadFile(filepath.Join("testdata", "authorization", "policy_test.go.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "internal", "articles", "publish_policy_test.go"), policy, 0644); err != nil {
		t.Fatal(err)
	}
	run("go", "test", "-count=1", "-run", "^TestUnimplementedPolicyDenies$", "./internal/articles")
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
	imports, _, ok := strings.Cut(string(data), "// AuthorizeRoutes ")
	if !ok {
		t.Fatal("cannot locate the generated AuthorizeRoutes provider")
	}
	if err := os.WriteFile(path, []byte(imports+string(editor)), 0644); err != nil {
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
		cmd.Env = testkit.IntegrationGoProcessEnv(t, fixtureBuildEnv())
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
		Published:    true,
		EnvOverrides: fixtureBuildEnv(),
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

// TestAuthorizationCustomIdentity proves a generated HTTP App can use its own identity and audit rules.
func TestAuthorizationCustomIdentity(t *testing.T) {
	dir := t.TempDir()
	testkit.RenderProjectWithForj(t, dir, testkit.RenderProjectRequest{
		Published: true,
		Config: project.Config{ProjectName: "Desk", GoModuleName: "example.com/desk", Render: project.RenderConfig{
			Components: project.Components{CLI: true, WebAPI: true, DatabaseSQLite: true, Authorization: true, RBAC: true},
		}},
	})
	files := map[string]string{
		"app/authorization_http.go":         "custom_routes.go.txt",
		"internal/notes/notes.go":           "custom_notes.go.txt",
		"internal/notes/collection.go":      "custom_collection.go.txt",
		"internal/testing/app/desk_test.go": "custom_test.go.txt",
	}
	for target, source := range files {
		data, err := os.ReadFile(filepath.Join("testdata", "authorization", source))
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, target)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	const mounts = "app/routes.go"
	const injector = "app/wire/inject_http_controllers_app.go"
	editGenerated(t, filepath.Join(dir, mounts), [][2]string{
		{`"example.com/desk/internal/hello"`, `"example.com/desk/internal/hello"
			"example.com/desk/internal/notes"`},
		{"helloController *hello.Controller,", "helloController *hello.Controller,\n notesController *notes.Controller,"},
		{"declared.Mount(helloController.Routes())", "declared.Mount(helloController.Routes())\n declared.Mount(notesController.Routes())"},
	})
	editGenerated(t, filepath.Join(dir, injector), [][2]string{
		{`"example.com/desk/internal/hello"`, `"example.com/desk/internal/hello"
			"example.com/desk/internal/notes"`},
		{"hello.NewController,", "hello.NewController,\n notes.NewController,"},
	})
	run := authorizationRunner(t, dir)
	run("gofmt", "-w", "app/authorization_http.go", mounts, injector, "internal/notes/notes.go", "internal/notes/collection.go", "internal/testing/app/desk_test.go")
	files[mounts], files[injector] = "", ""
	saved := make(map[string]string, len(files))
	for name := range files {
		source, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		saved[name] = string(source)
	}
	forj := testkit.EnsureIntegrationForjBinary(t)
	for range 2 {
		run(forj, "render")
		for name, want := range saved {
			source, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil || string(source) != want {
				t.Fatalf("render changed %s: %v", name, err)
			}
		}
	}
	out := run(forj, "route:list", "--json")
	for _, permission := range []string{"note:rename", "note:read", "note:export", "note:audit"} {
		if !strings.Contains(out, "permission:"+permission) {
			t.Fatalf("route list is missing %s: %s", permission, out)
		}
	}
	assertPublishedModules(t, run)
	if modules := run("go", "list", "-m", "all"); strings.Contains(modules, "github.com/goforj/auth/authapp ") {
		t.Fatal("custom identity unexpectedly requires the Auth component")
	}
	t.Log(run("go", "test", "-mod=readonly", "-race", "-v", "-count=1", "./internal/testing/app"))
}

// editGenerated applies each change exactly once so fixture drift fails at the customization step.
func editGenerated(t *testing.T, path string, edits [][2]string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	source := string(data)
	for _, edit := range edits {
		if strings.Count(source, edit[0]) != 1 {
			t.Fatalf("could not locate %q once in %s", edit[0], path)
		}
		source = strings.Replace(source, edit[0], edit[1], 1)
	}
	if err := os.WriteFile(path, []byte(source), 0644); err != nil {
		t.Fatal(err)
	}
}
