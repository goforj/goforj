package apiindex

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"testing"
)

// TestReturnedMountUses ties controller and middleware policy to mounts that actually reach the server.
func TestReturnedMountUses(t *testing.T) {
	const group = "var routes w.RouteMap; api := routes.Group(\"/api\"); protected := api.With(auth.RequireAuth); "
	for _, tt := range []struct {
		body, target string
		want         bool
	}{
		{group + "protected.Mount(users.Routes()); return routes.Groups()", "auth.RequireAuth", true},
		{group + "api.Mount(users.Routes()); return routes.Groups()", "auth.RequireAuth", false},
		{group + "api.Mount(users.Routes()); return routes.Groups()", "users.Routes", true},
		{group + "routes.Mount(users.Routes()); return routes.Groups()", "users.Routes", true},
		{group + "protected.Mount(users.Routes()); return routes.Groups()", "RequireAuth", false},
		{group + "api.Mount(other.users.Routes()); return routes.Groups()", "users.Routes", false},
		{group + "protected.Mount(users.Routes()); return other.Groups()", "auth.RequireAuth", false},
		{group + "if enabled { protected.Mount(users.Routes()) }; return routes.Groups()", "auth.RequireAuth", false},
		{"var routes fake.RouteMap; routes.Mount(users.Routes()); return routes.Groups()", "users.Routes", false},
	} {
		file, err := parser.ParseFile(token.NewFileSet(), "routes.go", "package app\nimport w \"goforj.dev/web\"\nfunc ProvideRoutes() []w.RouteGroup {"+tt.body+"}", 0)
		if err != nil {
			t.Fatal(err)
		}
		fn := file.Decls[1].(*ast.FuncDecl)
		if got := returnedMountUses(fn, sourcePolicyImportPaths(file), tt.target); got != tt.want {
			t.Errorf("%q reaches %q: got %t", tt.body, tt.target, got)
		}
	}
}

// TestGeneratedRoutePoliciesLegacyProvider preserves controller evidence from older App layouts.
func TestGeneratedRoutePoliciesLegacyProvider(t *testing.T) {
	const source = `package app
import ("example.com/app/internal/auth"; "goforj.dev/web")
func ProvideRoutes(authService *auth.Service) []web.RouteGroup {
	var routes web.RouteMap
	api := routes.Group("/api/v1")
	protected := api.With(authService.RequireAuth)
	protected.Mount(hello.Routes())
	return routes.Groups()
}
func ProvideAppRoutes(authController *auth.Controller) []web.RouteGroup {
	return []web.RouteGroup{web.NewRouteGroup("/api/v1", authController.Routes())}
}`
	path := filepath.Join(t.TempDir(), "routes.go")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	group, controller, err := generatedRoutePolicies(path, "example.com/app/internal/auth")
	if err != nil || !group || len(controller) != 1 || controller[0] != "Routes" {
		t.Fatalf("group and controller policy: %t, %v, %v", group, controller, err)
	}
}

// TestGeneratedRoutePoliciesUnavailableSource distinguishes an optional route file from a read failure.
func TestGeneratedRoutePoliciesUnavailableSource(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		path, auth string
		wantError  bool
	}{
		{"", "auth", false},
		{dir, "", false},
		{filepath.Join(dir, "missing.go"), "auth", false},
		{dir, "auth", true},
	} {
		group, controller, err := generatedRoutePolicies(tc.path, tc.auth)
		if group || len(controller) != 0 || (err != nil) != tc.wantError {
			t.Fatalf("%q, %q: group=%t, controller=%v, err=%v", tc.path, tc.auth, group, controller, err)
		}
	}
}
