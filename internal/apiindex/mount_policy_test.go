package apiindex

import (
	"go/ast"
	"go/parser"
	"go/token"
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
		{group + "protected.Mount(users.Routes()); return other.Groups()", "auth.RequireAuth", false},
		{group + "if enabled { protected.Mount(users.Routes()) }; return routes.Groups()", "auth.RequireAuth", false},
		{"var routes fake.RouteMap; routes.Mount(users.Routes()); return routes.Groups()", "users.Routes", false},
	} {
		file, err := parser.ParseFile(token.NewFileSet(), "routes.go", "package app\nimport w \"github.com/goforj/web\"\nfunc ProvideRoutes() []w.RouteGroup {"+tt.body+"}", 0)
		if err != nil {
			t.Fatal(err)
		}
		fn := file.Decls[1].(*ast.FuncDecl)
		if got := returnedMountUses(fn, sourcePolicyImportPaths(file), tt.target); got != tt.want {
			t.Errorf("%q reaches %q: got %t", tt.body, tt.target, got)
		}
	}
}
