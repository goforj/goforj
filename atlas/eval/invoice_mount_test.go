package eval

import (
	"go/parser"
	"go/token"
	"testing"
)

// TestProtectedInvoiceMount checks the assembled route scope and rejects unrelated middleware and duplicate exposure.
func TestProtectedInvoiceMount(t *testing.T) {
	for _, tc := range []struct {
		mount string
		want  bool
	}{
		{"guard.Mount(invoicesController.Routes())", true},
		{"api.Mount(invoicesController.Routes()); guard.Mount(helloController.Routes())", false},
		{"guard.Mount(invoicesController.Routes()); api.Mount(invoicesController.Routes())", false},
		{"if false { guard.Mount(invoicesController.Routes()) }", false},
		{"guard.Mount(helloController.Routes())", false},
	} {
		file, err := parser.ParseFile(token.NewFileSet(), "routes.go", "package app\nimport w \"github.com/goforj/web\"\nfunc ProvideRoutes() []w.RouteGroup { var routes w.RouteMap; api := routes.Group(\"/api/v1\"); guard := api.With(authService.RequireAuth); "+tc.mount+"; return routes.Groups() }", 0)
		if err != nil {
			t.Fatal(err)
		}
		if got := hasProtectedInvoiceMount(file); got != tc.want {
			t.Errorf("%s: got %v", tc.mount, got)
		}
	}
}
