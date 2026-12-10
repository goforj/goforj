package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/goforj/goforj/internal/atlas/config"
	"github.com/goforj/goforj/internal/atlas/diagnostics"
	atlasdocs "github.com/goforj/goforj/internal/atlas/docs"
	"github.com/goforj/goforj/internal/atlas/project"
	"github.com/goforj/goforj/internal/atlas/workflows"
	mcpgo "github.com/mark3labs/mcp-go/mcp"
)

// TestRegisteredToolResults checks the published tool names, request arguments, and Project evidence returned to agents.
func TestRegisteredToolResults(t *testing.T) {
	server := New(fixtureServer())
	for _, tc := range []struct {
		tool string
		args map[string]any
		want []string
	}{
		{tool: "application-info", want: []string{`"project":"demo"`, `"docs_revision":"rev1"`}},
		{tool: "project-layout", args: map[string]any{"app": "marketplace"}, want: []string{`"entrypoint":"cmd/marketplace/main.go"`}},
		{tool: "search-docs", args: map[string]any{"query": "make controller marketplace"}, want: []string{"Make Commands"}},
		{tool: "route-list", want: []string{"GET /health"}},
		{tool: "get-absolute-url", args: map[string]any{"path": "/health"}, want: []string{"http://localhost:3000/health"}},
		{tool: "browser-logs", args: map[string]any{"limit": 1}, want: []string{"hydrated"}},
		{tool: "metrics-metadata", args: map[string]any{"app": "app", "runtime": "http"}, want: []string{"http_requests_total"}},
		{
			tool: "runtime-snapshot",
			args: map[string]any{"app": "app", "runtime": "http", "path": "/health"},
			want: []string{`"absolute_url":"http://localhost:3000/health"`, `"confidence":"high"`, `"GET /health"`, `"browser_logs"`, `"targets":["`},
		},
		{
			tool: "debug-plan",
			args: map[string]any{"app": "app", "runtime": "http", "path": "/health"},
			want: []string{`"tool":"route-list"`, `"tool":"get-absolute-url"`, `"tool":"read-log-entries"`, `"confidence":"high"`},
		},
		{
			tool: "workflow-plan",
			args: map[string]any{"app": "marketplace", "task": "add checkout route"},
			want: []string{`"workflow_id":"goforj-add-http-route"`, "forj marketplace make:controller"},
		},
		{tool: "registration-points", args: map[string]any{"app": "marketplace"}, want: []string{"app/marketplace/routes.go"}},
		{tool: "validation-plan", args: map[string]any{"task": "add schedule"}, want: []string{"go test ./...", "schedule-list"}},
		{tool: "wire-diagnostics", args: map[string]any{"output": "wire: no provider found for *users.Service"}, want: []string{"missing-provider"}},
		{tool: "scenario-guide", args: map[string]any{"query": "job"}, want: []string{"scenarios/reports-generate-job.md"}},
		{tool: "resource-inventory", want: []string{`"databases"`, `"routes"`, `"queues"`, `"frontend_kit":"vue"`}},
		{
			tool: "generated-file-policy",
			args: map[string]any{"path": "app/wire/wire_gen.go"},
			want: []string{`"classification":"generated"`, `"editable":false`, `"preferred_action":"regenerate"`},
		},
		{
			tool: "command-advice",
			args: map[string]any{"app": "marketplace", "task": "add background job", "resource": "sync-catalog"},
			want: []string{"forj marketplace make:job sync-catalog"},
		},
		{
			tool: "docs-section-pack",
			args: map[string]any{"workflow_id": "goforj-add-http-route"},
			want: []string{`"workflow_id":"goforj-add-http-route"`, "Register a Route {#follow-the-complete-users-route}", `"alignment"`},
		},
		{tool: "version-alignment", want: []string{`"project_goforj_version":"0.18.0"`, `"docs_version":"0.18.0"`, `"aligned":`}},
		{tool: "workflow-scorecard", args: map[string]any{"capture_transcript": true}, want: []string{`"failed":0`, `"transcript"`}},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			tool := server.GetTool(tc.tool)
			if tool == nil {
				t.Fatalf("tool %q is not registered", tc.tool)
			}
			req := request(tc.args)
			req.Params.Name = tc.tool
			result, err := tool.Handler(t.Context(), req)
			if err != nil {
				t.Fatal(err)
			}
			if result.IsError {
				t.Fatalf("tool returned an error: %v", result.Content)
			}
			text := resultText(t, result)
			for _, want := range tc.want {
				if !strings.Contains(text, want) {
					t.Errorf("missing %q in %s", want, text)
				}
			}
		})
	}
}

func TestUnknownAppReturnsToolError(t *testing.T) {
	result, err := fixtureServer().routeList(context.Background(), request(map[string]any{"app": "missing"}))
	if err != nil {
		t.Fatalf("route list failed: %v", err)
	}
	if !result.IsError {
		t.Fatalf("expected tool error")
	}
}

func TestDatabaseQueryRejectsMutation(t *testing.T) {
	result, err := fixtureServer().databaseQuery(context.Background(), request(map[string]any{
		"connection": "default",
		"sql":        "delete from users",
	}))
	if err != nil {
		t.Fatalf("database query failed: %v", err)
	}
	if !result.IsError {
		t.Fatalf("expected tool error")
	}
}

func TestRuntimeSnapshotPartialEvidenceDoesNotInventFacts(t *testing.T) {
	server := fixtureServer()
	server.Inventory.Routes = nil
	server.Inventory.Resources = nil
	server.Diagnostics = diagnostics.StaticProvider{}
	result, err := server.runtimeSnapshot(context.Background(), request(map[string]any{"app": "app", "runtime": "http", "path": "/missing"}))
	if err != nil {
		t.Fatalf("runtime snapshot failed: %v", err)
	}
	text := resultText(t, result)
	if !strings.Contains(text, `"confidence":"low"`) ||
		!strings.Contains(text, "absolute-url") ||
		!strings.Contains(text, "routes") ||
		strings.Contains(text, "localhost:3000") {
		t.Fatalf("unexpected result %s", text)
	}
}

func TestGeneratedFilePolicyUsesProjectOwnershipOverrides(t *testing.T) {
	root := t.TempDir()
	if err := config.Save(root, config.Config{
		OwnershipRules: []config.OwnershipRuleConfig{{
			Pattern:         "docs/generated/**",
			Classification:  "generated-docs",
			Editable:        false,
			PreferredAction: "regenerate",
			ChangeThrough:   "forj docs:generate",
			Reason:          "Generated API docs are owned by the docs generator.",
		}},
	}); err != nil {
		t.Fatalf("save config: %v", err)
	}
	server := fixtureServer()
	server.Project.Root = root
	result, err := server.generatedFilePolicy(context.Background(), request(map[string]any{"path": "docs/generated/api.md"}))
	if err != nil {
		t.Fatalf("generated file policy failed: %v", err)
	}
	text := resultText(t, result)
	if !strings.Contains(text, `"classification":"generated-docs"`) || !strings.Contains(text, `"matched_rule":"docs/generated/**"`) || !strings.Contains(text, `"change_through":"forj docs:generate"`) {
		t.Fatalf("unexpected result %s", text)
	}
}

// request builds an MCP tool call with the supplied arguments.
func request(args map[string]any) mcpgo.CallToolRequest {
	return mcpgo.CallToolRequest{
		Params: mcpgo.CallToolParams{
			Arguments: args,
		},
	}
}

// resultText extracts the MCP text payload for assertions.
func resultText(t *testing.T, result *mcpgo.CallToolResult) string {
	t.Helper()
	content, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatalf("marshal result content: %v", err)
	}
	return string(content)
}

// fixtureServer creates a server with predictable Project facts for MCP tool tests.
func fixtureServer() Server {
	return Server{
		Version: "test",
		Project: project.Project{
			Name:          "demo",
			GoVersion:     "1.24",
			GoForjVersion: "0.18.0",
			Components:    []string{"web-api", "jobs"},
			FrontendKit:   "vue",
			Apps: []project.App{
				{Name: "app", Default: true, Runtimes: []string{"http", "jobs"}},
				{Name: "marketplace", Runtimes: []string{"http"}},
			},
		},
		Docs: atlasdocs.StaticProvider{
			DocsMeta: atlasdocs.Manifest{Version: "0.18.0", Revision: "rev1"},
			Docs: []atlasdocs.Document{
				{
					Path:  "apps.md",
					Title: "Apps",
					Content: `# Apps

## Make Commands

Use forj marketplace make:controller checkout.
`,
				},
				{
					Path:  "scenarios/reports-generate-job.md",
					Title: "Reports Generate Job",
					Content: `# Reports Generate Job

## What You Will Build

Dispatch durable reports:generate work from a users.created subscriber and process it with a queue worker.
`,
				},
				{Path: "developer-tools/wiring-recipes.md", Content: "# Wiring\n\n## Named Resource\n\nSelect the named dependency from the injected manager."},
				{
					Path:  "applications/routes.md",
					Title: "Routes",
					Content: `# Routes

## Register a Route {#follow-the-complete-users-route}

Application route composition lives in app routes.
`,
				},
				{
					Path:  "applications/controllers.md",
					Title: "Controllers",
					Content: `# Controllers

## Generate a Controller

Controllers translate HTTP into service calls.
`,
				},
				{
					Path:  "developer-tools/wiring-recipes.md",
					Title: "Wiring Recipes",
					Content: `# Wiring Recipes

## HTTP Controller

Controllers belong in the HTTP controller set.
`,
				},
			},
		},
		Inventory: Inventory{
			Routes: map[string][]string{
				"app":         {"GET /health"},
				"marketplace": {"GET /checkout"},
			},
			Queues:     []string{"reports"},
			Caches:     []string{"profiles"},
			Disks:      []string{"uploads"},
			EventBuses: []string{"default"},
			Resources:  []workflows.ResourceLink{{ID: "app", Label: "App", URL: "http://localhost:3000", Category: "app", Source: "test"}},
		},
		Diagnostics: diagnostics.StaticProvider{
			Connections: []diagnostics.DatabaseConnection{{Name: "default", Driver: "sqlite"}},
			Queries: map[string]diagnostics.QueryResult{
				"select * from users": {Connection: "default", Columns: []string{"id"}},
			},
			Logs: []diagnostics.LogEntry{
				{App: "app", Runtime: "http", Level: "info", Message: "started"},
				{App: "app", Runtime: "http", Level: "error", Message: "failed"},
			},
			BaseURLs: map[string]string{"app": "http://localhost:3000"},
			Browser: []diagnostics.BrowserLogEntry{
				{App: "app", Level: "info", Message: "hydrated"},
			},
			Metrics: map[string]diagnostics.MetricsMetadata{
				"app/http": {
					App:     "app",
					Runtime: "http",
					Labels:  map[string]string{"app": "app", "runtime": "http"},
					Counters: []string{
						"http_requests_total",
					},
					Targets: []string{"http://localhost:3000/metrics"},
				},
			},
		},
	}
}
