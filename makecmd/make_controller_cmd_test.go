package makecmd

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/goforj/goforj/makecmd/internal/makertest"
)

func TestControllerCmdRejectsCreateDryRun(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)

	cmd := &ControllerCmd{Name: "Invoices:Show", OutputDir: defaultControllerOutputDir, DryRun: true}
	err := cmd.Run()
	if err == nil || err.Error() != "--dry-run is only supported with --remove" {
		t.Fatalf("Run() error = %v", err)
	}
	makertest.AssertMissing(t, filepath.Join("internal", "invoices", "show", "controller.go"))
}

func TestControllerCmdRemoveDeletesFileAndWiring(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)

	makertest.WriteFile(t, "go.mod", "module example.com/testapp\n\ngo 1.24\n")
	makertest.WriteFile(t, filepath.Join("wire", "inject_http_controllers_app.go"), `package wire

import "github.com/goforj/wire"

var appHttpControllerSet = wire.NewSet(
)
`)
	makertest.WriteFile(t, filepath.Join("internal", "router", "routes_registry.go"), `package router

import "github.com/goforj/web"

func ProvideAppRoutes(
) []web.Route {
	var publicRoutes []web.Route
	return publicRoutes
}
`)

	create := &ControllerCmd{Name: "Billing:Reports", OutputDir: defaultControllerOutputDir}
	if err := create.Run(); err != nil {
		t.Fatalf("create controller: %v", err)
	}

	outputPath := filepath.Join("internal", "billing", "reports", "controller.go")
	makertest.AssertContains(t, outputPath, []string{
		"package reports",
		`web.NewRoute(http.MethodGet, "/billing/reports", c.Get)`,
	})
	makertest.AssertContains(t, filepath.Join("wire", "inject_http_controllers_app.go"), []string{
		`billingReports "example.com/testapp/internal/billing/reports"`,
		"billingReports.NewController",
	})
	makertest.AssertContains(t, filepath.Join("internal", "router", "routes_registry.go"), []string{
		`billingReports "example.com/testapp/internal/billing/reports"`,
		"billingReportsController *billingReports.Controller",
		"publicRoutes = append(publicRoutes, billingReportsController.Routes()...)",
	})

	remove := &ControllerCmd{Name: "Billing:Reports", OutputDir: defaultControllerOutputDir, Remove: true}
	if err := remove.Run(); err != nil {
		t.Fatalf("remove controller: %v", err)
	}

	makertest.AssertMissing(t, outputPath)
	makertest.AssertNotContains(t, filepath.Join("wire", "inject_http_controllers_app.go"), []string{
		`billingReports "example.com/testapp/internal/billing/reports"`,
		"billingReports.NewController",
	})
	makertest.AssertNotContains(t, filepath.Join("internal", "router", "routes_registry.go"), []string{
		`billingReports "example.com/testapp/internal/billing/reports"`,
		"billingReportsController *billingReports.Controller",
		"publicRoutes = append(publicRoutes, billingReportsController.Routes()...)",
	})
}

func TestControllerCmdUsesActiveApp(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("FORJ_APP", "reporting")

	makertest.WriteFile(t, "go.mod", "module example.com/testapp\n\ngo 1.24\n")
	makertest.WriteFile(t, filepath.Join("app", "wire", "inject_http_controllers_app.go"), `package wire

import "github.com/goforj/wire"

var appHttpControllerSet = wire.NewSet(
)
`)
	makertest.WriteFile(t, filepath.Join("app", "routes.go"), `package app

import (
	"github.com/goforj/web"
	"slices"
)

func ProvideRoutes(
) []web.Route {
	publicRoutes := slices.Concat(
		[]web.Route{},
	)
	return publicRoutes
}
`)
	makertest.WriteFile(t, filepath.Join("app", "reporting", "wire", "inject_http_controllers_app.go"), `package wire

import "github.com/goforj/wire"

var appHttpControllerSet = wire.NewSet(
)
`)
	makertest.WriteFile(t, filepath.Join("app", "reporting", "routes.go"), `package reportingapp

import (
	"github.com/goforj/web"
	"slices"
)

func ProvideRoutes(
) []web.Route {
	publicRoutes := slices.Concat(
		[]web.Route{},
	)
	return publicRoutes
}
`)

	cmd := &ControllerCmd{Name: "Billing:Reports", OutputDir: defaultControllerOutputDir}
	if err := cmd.Run(); err != nil {
		t.Fatalf("create targeted controller: %v", err)
	}

	makertest.AssertContains(t, filepath.Join("app", "reporting", "wire", "inject_http_controllers_app.go"), []string{
		`billingReports "example.com/testapp/internal/billing/reports"`,
		"billingReports.NewController",
	})
	makertest.AssertContains(t, filepath.Join("app", "reporting", "routes.go"), []string{
		`billingReports "example.com/testapp/internal/billing/reports"`,
		"billingReportsController *billingReports.Controller",
		"billingReportsController.Routes(),",
	})
	makertest.AssertNotContains(t, filepath.Join("app", "wire", "inject_http_controllers_app.go"), []string{
		`billingReports "example.com/testapp/internal/billing/reports"`,
		"billingReports.NewController",
	})
	makertest.AssertNotContains(t, filepath.Join("app", "routes.go"), []string{
		`billingReports "example.com/testapp/internal/billing/reports"`,
		"billingReportsController *billingReports.Controller",
	})
}

// TestControllerMountEdits checks structural edits after the App owner renames scopes or moves a mount.
func TestControllerMountEdits(t *testing.T) {
	const start = "package app\nimport w \"github.com/goforj/web\"\nfunc ProvideRoutes(hello *hello.Controller) []w.RouteGroup {\nvar m w.RouteMap\n"
	const end = "\nreturn m.Groups()\n}\n"
	param := "usersController"
	for _, tt := range []struct{ name, body, want string }{
		{"renamed API", "v1 := m.Group(\"/api/v1\")\nv1.Mount(hello.Routes())", "v1.Mount(usersController.Routes())"},
		{"root App", "m.Mount(hello.Routes())", "m.Mount(usersController.Routes())"},
		{"custom prefix", "v2 := m.Group(\"/api/v2\")\nv2.Mount(hello.Routes())", "v2.Mount(usersController.Routes())"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			lines, recognized, err := editControllerMount(start+tt.body+end, param, "users", false)
			if err != nil || !recognized {
				t.Fatalf("mount: recognized=%t, error=%v", recognized, err)
			}
			source := strings.Join(lines, "\n")
			if !strings.Contains(source, tt.want) {
				t.Fatalf("missing %s in %s", tt.want, source)
			}
			lines, _, err = editControllerMount(source, param, "users", false)
			if err != nil || strings.Join(lines, "\n") != source {
				t.Fatalf("retry changed the mount: %v", err)
			}
			lines, _, err = editControllerMount(source, param, "users", true)
			if err != nil || strings.Contains(strings.Join(lines, "\n"), param) {
				t.Fatalf("remove failed: %v\n%s", err, lines)
			}
		})
	}
	for _, body := range []string{"a:=m.Group(\"/one\"); b:=m.Group(\"/two\")", "a:=m.Group(\"/api/v1\"); b:=m.Group(\"/api/v1\")"} {
		if _, _, err := editControllerMount(start+body+end, param, "users", false); err == nil {
			t.Fatalf("accepted ambiguous mount destination: %s", body)
		}
	}
}

// TestControllerMountPreservesSectionComments keeps an added public controller above the authentication boundary.
func TestControllerMountPreservesSectionComments(t *testing.T) {
	const source = `package app
import "github.com/goforj/web"
func ProvideRoutes(hello *hello.Controller) []web.RouteGroup {
	var routes web.RouteMap

	// API routes.
	api := routes.Group("/api/v1") // Older clients use this prefix.

	// Authenticated routes.
	protected := api.With(requireAuth)
	protected.Mount(hello.Routes())

	return routes.Groups()
}`
	lines, recognized, err := editControllerMount(source, "usersController", "users", false)
	const want = `// API routes.
	api := routes.Group("/api/v1") // Older clients use this prefix.
	api.Mount(usersController.Routes())

	// Authenticated routes.
	protected := api.With(requireAuth)`
	got := strings.Join(lines, "\n")
	if err != nil || !recognized || !strings.Contains(got, want) {
		t.Fatalf("adding a controller changed section comments: %v\n%s", err, got)
	}
}

// TestRemoveLastProtectedMount preserves a compiling App when a controller had a dedicated scope.
func TestRemoveLastProtectedMount(t *testing.T) {
	source := `package app
import "github.com/goforj/web"
func ProvideRoutes(usersController *users.Controller) []web.RouteGroup {
	var routes web.RouteMap

	// API routes.
	api := routes.Group("/api/v1")

	// Authenticated routes.
	protected := api.With(requireAuth)
	protected.Mount(usersController.Routes())

	return routes.Groups()
}`
	lines, recognized, err := editControllerMount(source, "usersController", "users", true)
	got := strings.Join(lines, "\n")
	if err != nil || !recognized || strings.Contains(got, "protected") || strings.Contains(got, "api :=") || strings.Contains(got, "// API routes.") || strings.Contains(got, "// Authenticated routes.") {
		t.Fatalf("removing last mount: %v\n%s", err, got)
	}
}

// TestControllerMountRejectsCustomDependencyEdits preserves an owner's parameter and custom uses.
func TestControllerMountRejectsCustomDependencyEdits(t *testing.T) {
	const head = "package app\nimport \"github.com/goforj/web\"\nfunc ProvideRoutes("
	const body = ") []web.RouteGroup { var routes web.RouteMap; "
	for _, tc := range []struct {
		source string
		remove bool
	}{
		{head + "usersController *custom.Service" + body + "return routes.Groups() }", false},
		{head + "usersController *users.Controller" + body + "use(usersController); return routes.Groups() }", true},
		{head + "usersController, other *users.Controller" + body + "return routes.Groups() }", true},
		{"package app\nfunc ProvideRoutes(", false},
	} {
		if _, _, err := editControllerMount(tc.source, "usersController", "users", tc.remove); err == nil {
			t.Fatalf("expected an edit error for %s", tc.source)
		}
	}
}
