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
		"forj deploy --dry-run",
		"forj restart app",
		"forj use production logs --tail 30 migrate_app",
		"forj deploy --dry-run --publish 9000:game:7000/udp",
		"forj deploy --publish none",
		"Withdrawn routes stay closed",
		"DB_SUPPORTED_DRIVERS",
		"forj -- build --help",
		"An existing deployment still needs confirmation",
		"forj backup:plan",
		"Forwarding TCP to an HTTP port bypasses managed HTTPS",
		"starts GoForj Ingress on ports 80 and 443",
		"forj-ingress-data",
		"/etc/forj/ingress.yml",
		"forj use production --help",
		"forj use production ps",
		"forj use local",
		"for this user and checkout across terminals",
		"Source commands such as `forj build`",
		"Runtime commands such as `forj ps`",
		"Production credentials, active and previous releases",
		"deploy.yaml",
		"deploy/<target>/compose.override.yaml",
		"forj deploy:settings --out DIR",
		"pending.recovery",
		"even for code-only changes",
		"forj deploy:ci --target production",
		"A replacement Docker daemon starts new release history",
		"Review any destination marked `!`",
		"CI ignores personal target selections and cannot set or clear them",
		"--target production --no-interaction",
		"reuses host secrets and release history",
		"forj host:provision USER@HOST --dry-run",
		"Installing just the Compose plugin leaves Docker access unchanged",
		"passwordless sudo with `--provision --grant-docker-access`",
		"absolute paths on the Docker host for runtime mounts",
		"forj-deploy-<target>.yml",
		"Supervise this foreground process",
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

// TestComposeAvoidsCheckoutOwnedDeploymentState prevents obsolete recovery and console instructions.
func TestComposeAvoidsCheckoutOwnedDeploymentState(t *testing.T) {
	content := Compose(project.Project{Name: "invoices"})
	for _, obsolete := range []string{
		"interactive console",
		"deployment console",
		"deploy/production.yml",
		"FORJ_PRODUCTION_ENV",
		"same source checkout",
		"fresh CI checkout has no previous build",
		"Restore the original file before deploying",
	} {
		if strings.Contains(content, obsolete) {
			t.Errorf("Compose() includes obsolete deployment guidance %q", obsolete)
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
		{"vue", "goforj-vue-starter-kit", "goforj-shadcn-vue"},
		{"react", "goforj-react-starter-kit", "goforj-shadcn-react"},
		{"templ_htmx", "goforj-templ-htmx-starter-kit", "goforj-templ-components"},
	} {
		t.Run(tc.kit, func(t *testing.T) {
			body := Compose(project.Project{Name: "support", FrontendKit: tc.kit})
			for _, want := range []string{tc.name, tc.component, "cmd/<app>/frontend/"} {
				if !strings.Contains(body, want) {
					t.Errorf("missing %q", want)
				}
			}
			if strings.Contains(body, "ask once") {
				t.Error("starter should default to its installed components")
			}
			if tc.kit == "templ_htmx" && strings.Contains(body, "shadcn") {
				t.Error("templ inherited SPA instructions")
			}
			for _, want := range []string{"goforj-frontend-app-builder", "goforj-impeccable", "goforj-ui-quality-gates", "neutral surfaces", "failed saves", "review.mjs"} {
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
