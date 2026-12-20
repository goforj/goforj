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
		Config: project.Config{ProjectName: "Portal", GoModuleName: "example.com/portal", Render: project.RenderConfig{Components: components}, Apps: map[string]project.AppConfig{"worker": {Components: worker}}},
	}
	testkit.RenderProjectWithForj(t, dir, request)
	forj := testkit.EnsureIntegrationForjBinary(t)
	run := func(program string, args ...string) string {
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
	run(forj, "make:policy", "articles:publish")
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
	path := filepath.Join(dir, "app", "authorization_http.go")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	source := string(data)
	for _, change := range [][2]string{
		{"import (", "import (\n \"strconv\"\n \"github.com/goforj/authz/rbac\""},
		{"AuthorizeRoutes(groups DeclaredRoutes)", "AuthorizeRoutes(groups DeclaredRoutes, roles *rbac.Store)"},
		{`"GET /api/v1/hello": {Authenticated: true}`, `"GET /api/v1/hello": {Permission:"hello:read"}, "GET /api/v1/baseline": {Public:true}, "GET /api/v1/editor": {Authenticated:true}, "POST /api/v1/publish": {Permission:"publish"}, "POST /api/v1/readers": {Permission:"roles:manage"}`},
		{"return authz.Grants{}, nil", `grants,err:=roles.Grants(r.Context(), "north", strconv.FormatInt(auth.CurrentUser(r).ID, 10)); r.Set("grants",grants);r.Set("roles",roles); return grants,err`},
	} {
		if strings.Count(source, change[0]) != 1 {
			t.Fatalf("expected unique source %q", change[0])
		}
		source = strings.Replace(source, change[0], change[1], 1)
	}
	if err := os.WriteFile(path, []byte(source), 0644); err != nil {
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
	run("go", "test", "-count=1", "./...")
	t.Log(run("go", "test", "-run", "^$", "-bench", "BenchmarkPortal", "-benchmem", "-benchtime=500x", "./internal/testing/app"))
}
