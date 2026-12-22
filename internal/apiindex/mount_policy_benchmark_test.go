package apiindex

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// BenchmarkRoutePolicy compares equivalent App providers at the AST and source-file entry points.
func BenchmarkRoutePolicy(b *testing.B) {
	for _, controllers := range []int{2, 16, 128} {
		for _, style := range []string{"legacy", "scoped"} {
			b.Run(fmt.Sprintf("%d/%s", controllers, style), func(b *testing.B) {
				source := routePolicyBenchmarkSource(controllers, style)
				path := filepath.Join(b.TempDir(), "routes.go")
				if err := os.WriteFile(path, []byte(source), 0600); err != nil {
					b.Fatal(err)
				}
				file, err := parser.ParseFile(token.NewFileSet(), path, source, 0)
				if err != nil {
					b.Fatal(err)
				}
				fn := file.Decls[len(file.Decls)-1].(*ast.FuncDecl)
				imports := sourcePolicyImportPaths(file)
				b.Run("AST", func(b *testing.B) {
					b.ReportAllocs()
					for b.Loop() {
						if !routeProviderReturnsPolicy(fn, imports, "authService.RequireAuth") {
							b.Fatal("missing authentication policy")
						}
					}
				})
				b.Run("file", func(b *testing.B) {
					b.ReportAllocs()
					for b.Loop() {
						group, controller, err := generatedRoutePolicies(path, "example.com/app/internal/auth")
						if err != nil || !group || len(controller) != 1 || controller[0] != "Routes" {
							b.Fatalf("group and controller policy: %t, %v, %v", group, controller, err)
						}
					}
				})
			})
		}
	}
}

// routePolicyBenchmarkSource splits the same controllers evenly between public and authenticated routes.
func routePolicyBenchmarkSource(count int, style string) string {
	var s strings.Builder
	s.WriteString("package app\nimport (\"goforj.dev/web\"; \"example.com/app/internal/auth\"; \"example.com/app/internal/resource\"")
	if style == "legacy" {
		s.WriteString("; \"slices\"")
	}
	s.WriteString(")\nfunc ProvideRoutes(authService *auth.Service, authController *auth.Controller")
	sets := make([]string, count)
	sets[0] = "authController.Routes()"
	for i := 1; i < count; i++ {
		fmt.Fprintf(&s, ", c%d *resource.Controller", i)
		sets[i] = fmt.Sprintf("c%d.Routes()", i)
	}
	s.WriteString(") []web.RouteGroup {\n")
	if style == "legacy" {
		fmt.Fprintf(&s, "groups := []web.RouteGroup{}\npublic := slices.Concat(%s)\ngroups = append(groups, web.NewRouteGroup(\"/api/v1\", public))\n", strings.Join(sets[:count/2], ", "))
		fmt.Fprintf(&s, "protected := slices.Concat(%s)\ngroups = append(groups, web.NewRouteGroup(\"/api/v1\", protected, authService.RequireAuth))\nreturn groups\n}", strings.Join(sets[count/2:], ", "))
		return s.String()
	}
	s.WriteString("var routes web.RouteMap\napi := routes.Group(\"/api/v1\")\n")
	for _, set := range sets[:count/2] {
		fmt.Fprintf(&s, "api.Mount(%s)\n", set)
	}
	s.WriteString("protected := api.With(authService.RequireAuth)\n")
	for _, set := range sets[count/2:] {
		fmt.Fprintf(&s, "protected.Mount(%s)\n", set)
	}
	s.WriteString("return routes.Groups()\n}")
	return s.String()
}
