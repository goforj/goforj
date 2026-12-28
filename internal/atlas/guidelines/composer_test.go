package guidelines

import (
	"strings"
	"testing"

	"goforj.dev/internal/atlas/project"
)

// TestComposeCarriesTheBaselineFrameworkContract protects the standalone guidance treatment from silent dilution.
func TestComposeCarriesTheBaselineFrameworkContract(t *testing.T) {
	content := Compose(project.Project{
		Name:          "invoices",
		GoForjVersion: "0.24.0",
		Apps: []project.App{
			{Name: "app", Default: true, Runtimes: []string{"http"}},
			{Name: "admin", Runtimes: []string{"http", "cli"}},
		},
	})
	for _, expected := range []string{
		"Inspect `.goforj.yml`",
		"Before writing or delegating persistence code",
		"Reserve direct database/sql calls",
		"The `forj` binary you invoke runs the command.",
		"The App uses the dependencies in `go.mod`.",
		"Keep the App's configured database",
		"DB_SUPPORTED_DRIVERS",
		"use the matching `forj make:*` generator",
		"`forj admin make:controller reports`",
		"`forj make:job invoices:receipt`",
		"Never edit `wire_gen.go`",
		"map foreign keys from child tables to their parents",
		"A foreign key alone does not justify a shared migration",
		"parent filename sorts before the child filename",
		"put each provider on its own line",
		"Keep short method chains on one line",
		"fit within 100 columns, including indentation",
		"Above 100 columns, wrap between calls",
		"cmd.Name(...).Summary(...)",
		"put each stage on its own line",
		"Leave the dot at the end of the preceding line",
		"Keep related arguments together",
		"HTTP requests, validation rules and other builders",
		"put each predicate on its own line with a trailing comma",
		"db.Query[Ticket]().ByID(ctx, id)",
		"review changed Go files for dense method chains",
		"long composite literals",
		"put each field on its own line with a trailing comma",
		"Point{X: x, Y: y}",
		"call a typed service method",
		"Replace scaffold comments when behavior changes",
		"s.CreateTable(\"posts\",\n       schema.ID(\"id\"),\n       schema.Text(\"title\"),\n   )",
		`s.AddColumn("posts", schema.Text("visibility").Default("private"))`,
		`s.DropColumn("posts", "visibility")`,
		"go doc goforj.dev/schema.Editor",
		"flat, self-contained, and portable",
		"can stand on its own",
		"avoid Java/PHP-style category nesting",
		"Keep controllers, commands, jobs, and schedules thin",
		"`wire/inject_services_app.go`",
		"inject the resource manager",
		"Compose typed queries",
		"forj make:model posts --package posts",
		"db.Query[posts.Post]().All(ctx)",
		"queries_gen.go",
		"Use the transaction session",
		"documentation matching the Project's GoForj version",
		"ask before inventing a convention",
		"before running generators, builds",
		"`admin`: runtimes `http`, `cli`",
	} {
		if !strings.Contains(content, expected) {
			t.Fatalf("Compose() missing %q:\n%s", expected, content)
		}
	}
}

// TestComposePermitsIntentionalManualOwnership keeps generator-first guidance from becoming an inflexible prohibition.
func TestComposePermitsIntentionalManualOwnership(t *testing.T) {
	content := Compose(project.Project{Name: "minimal"})
	if !strings.Contains(content, "intentionally should not be registered") || !strings.Contains(content, "manual implementation") {
		t.Fatalf("Compose() omitted the advanced ownership escape hatch:\n%s", content)
	}
}

// TestStarterKitGuidance makes the design choice discoverable without MCP or installed skills.
func TestStarterKitGuidance(t *testing.T) {
	for _, tc := range []struct{ kit, name, component string }{
		{"vue", "goforj-vue-starter-kit", "shadcn-vue"},
		{"react", "goforj-react-starter-kit", "shadcn/ui"},
		{"templ_htmx", "goforj-templ-htmx-starter-kit", "shared layout"},
	} {
		t.Run(tc.kit, func(t *testing.T) {
			body := Compose(project.Project{Name: "support", FrontendKit: tc.kit})
			for _, want := range []string{tc.name, tc.component, "cmd/<app>/frontend/"} {
				if !strings.Contains(body, want) {
					t.Errorf("missing %q", want)
				}
			}
			if tc.kit == "templ_htmx" {
				if strings.Contains(body, "shadcn") {
					t.Error("templ inherited SPA instructions")
				}
				return
			}
			if tc.kit == "vue" {
				if strings.Contains(body, "ask once") {
					t.Error("Vue should default to the installed kit")
				}
				for _, want := range []string{"goforj-frontend-app-builder", "goforj-shadcn-vue", "goforj-impeccable", "goforj-ui-quality-gates", "SidebarMenuButton", "neutral surfaces"} {
					if !strings.Contains(body, want) {
						t.Errorf("missing %q", want)
					}
				}
				return
			}
			for _, want := range []string{"ask once", "existing frontend already selects reuse", "unattended runs", "custom design"} {
				if !strings.Contains(body, want) {
					t.Errorf("missing %q", want)
				}
			}
		})
	}
	for _, kit := range []string{"", "none", "custom"} {
		if strings.Contains(Compose(project.Project{Name: "cli", FrontendKit: kit}), "## Frontend") {
			t.Errorf("unexpected kit for %q", kit)
		}
	}
}
