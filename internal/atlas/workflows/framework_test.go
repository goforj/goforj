package workflows

import (
	"slices"
	"strings"
	"testing"

	"goforj.dev/internal/atlas/docs"
	"goforj.dev/internal/atlas/skills"
)

// TestFrameworkTopicDiscovery exercises read-only discovery independently of generator selection.
func TestFrameworkTopicDiscovery(t *testing.T) {
	prompts := map[string]string{
		"Routing":                     "mount routes",
		"Handlers":                    "a controller",
		"Application Services":        "dependency injection",
		"Middleware":                  "a request body limit",
		"Requests":                    "query parameters",
		"Validation":                  "input validation",
		"Responses":                   "return JSON",
		"URL Generation":              "build a URL",
		"Session":                     "the signed-in user",
		"Cookies":                     "a preference cookie",
		"CSRF Protection":             "cross-site request forgery",
		"Error Handling":              "handle errors",
		"Logging":                     "structured logs",
		"Tracing":                     "OpenTelemetry spans",
		"Cache":                       "caching",
		"Console Commands":            "a CLI command",
		"Events":                      "event subscribers",
		"Feature Flags":               "a feature flag",
		"File Storage":                "file uploads",
		"HTTP Client":                 "an outbound HTTP call",
		"Jobs, Events, and Schedules": "background work",
		"Mail":                        "sending email",
		"Notifications":               "a notification",
		"Queues":                      "a queue worker",
		"Rate Limiting":               "throttling",
		"Search":                      "catalog search",
		"Task Scheduling":             "a recurring task",
		"WebSockets":                  "a WebSocket",
	}
	for _, guide := range skills.FrameworkGuides() {
		for _, topic := range guide.Topics {
			task := "Explain " + prompts[topic.Title]
			plan, ok := Plan(fixtureContext(), PlanRequest{Task: task})
			if !ok || len(plan.Commands) != 0 || len(plan.Files) != 0 || !slices.ContainsFunc(plan.Docs, func(ref DocReference) bool {
				return ref.Path == topic.Path+".md" && ref.Heading == topic.Heading && strings.Contains(ref.Reason, guide.Name)
			}) {
				t.Errorf("%q missing %s: %v", task, topic.Title, plan.Docs)
			}
			delete(prompts, topic.Title)
		}
	}
	if len(prompts) != 0 {
		t.Errorf("uncovered topics: %v", prompts)
	}
}

// TestFrameworkChanges distinguishes editing an existing route from generating a new one.
func TestFrameworkChanges(t *testing.T) {
	for _, task := range []string{
		"Add rate limiting to the existing route",
		"Add rate limiting to a route",
		"Add caching for the post list",
		"Add logging to the request",
		"Configure file storage for uploads",
		"Add an HTTP client for invoices",
		"Protect existing browser writes with CSRF",
		"Update request validation for PATCH settings",
		"Instrument requests with tracing",
	} {
		plan, ok := Plan(fixtureContext(), PlanRequest{Task: task, App: "marketplace"})
		if !ok || !slices.Equal(plan.Commands, []string{"forj marketplace build", "go test ./..."}) || len(plan.Files) == 0 || !strings.HasPrefix(plan.Files[0]+"/", "app/marketplace/") {
			t.Errorf("%s: %v %v", task, plan.Commands, plan.Files)
		}
	}
	for _, task := range []string{"Create a route with rate limiting and input validation", "Add POST /feedback with validation and rate limiting", "Add POST /feedback and validate input before returning 429"} {
		plan, _ := Plan(fixtureContext(), PlanRequest{Task: task})
		if plan.WorkflowID != "goforj-add-http-route" || !slices.Contains(plan.WorkflowIDs, "goforj-add-http-route") || !docsContain(plan.Docs, "applications/rate-limiting.md") || !docsContain(plan.Docs, "applications/requests-validation.md") {
			t.Errorf("mixed plan for %q: %v %v", task, plan.WorkflowIDs, plan.Docs)
		}
	}
}

// TestFrameworkKeywords keeps ordinary prose and documentation searches out of unrelated guides.
func TestFrameworkKeywords(t *testing.T) {
	for _, task := range []string{"Search docs for middleware", "Explain email", "Explain traceable identifiers", "Explain the commandment"} {
		plan, _ := Plan(fixtureContext(), PlanRequest{Task: task})
		for _, path := range []string{"applications/search.md", "applications/tracing.md", "applications/commands.md"} {
			if docsContain(plan.Docs, path) {
				t.Errorf("%q unexpectedly matched %s", task, path)
			}
		}
	}
}

// TestFrameworkSectionPack verifies that MCP retrieves the implementation section for the selected policy.
func TestFrameworkSectionPack(t *testing.T) {
	provider := docs.StaticProvider{Docs: []docs.Document{{Path: "applications/rate-limiting.md", Content: "# Rate Limiting\n\n## Limit the User Route\n\nShare the configured limiter."}}}
	pack, err := DocsSectionPack(t.Context(), provider, "", "Add rate limiting to an existing route", 80)
	if err != nil || len(pack.Sections) == 0 || !pack.Sections[0].Found || pack.Sections[0].Reference.Path != "applications/rate-limiting.md" {
		t.Fatalf("rate limit section: %v, %v", pack, err)
	}
}

// TestMigrationPlanning keeps standalone schema requests out of controller and model generation.
func TestMigrationPlanning(t *testing.T) {
	for _, task := range []string{"Add a status column to invoices", "Create a migration for the default connection", "Add a unique index to posts", "Create a photos table", "Add an index on invoices.created_at"} {
		plan, ok := Plan(fixtureContext(), PlanRequest{App: "marketplace", Task: task})
		if !ok || plan.WorkflowID != "goforj-add-migration" || !slices.Equal(plan.Commands, []string{"forj marketplace make:migration <name>", "forj marketplace migrate --dry-run", "forj marketplace build", "go test ./..."}) || !slices.ContainsFunc(plan.Steps, func(step PlanStep) bool {
			return strings.Contains(step.Action, "s.AddColumn") && strings.Contains(step.Action, "s.DropColumn")
		}) {
			t.Errorf("%s: %#v", task, plan)
		}
	}
	for _, task := range []string{"Add columns to a CSV report", "Create a grid layout with three columns", "Add a dashboard table"} {
		ids := ClassifyAll(task)
		if slices.Contains(ids, "goforj-add-data-resource") || slices.Contains(ids, "goforj-add-migration") {
			t.Errorf("unexpected database workflow for %q: %v", task, ids)
		}
	}
	for _, task := range []string{"Add a migration and a repository", "Explain migrations"} {
		if slices.Contains(ClassifyAll(task), "goforj-add-migration") {
			t.Errorf("unexpected migration-only plan for %q", task)
		}
	}
}

// TestExplicitMethodWithResource keeps the primary route in plans that also need resource setup.
func TestExplicitMethodWithResource(t *testing.T) {
	for _, task := range []string{"Add POST /reports behind a feature flag", "Create GET /alerts and send a notification", "Implement `PATCH /users/:id` with input validation"} {
		plan, ok := Plan(fixtureContext(), PlanRequest{Task: task})
		if !ok || plan.WorkflowID != "goforj-add-http-route" || !slices.Contains(plan.WorkflowIDs, plan.WorkflowID) || !slices.Contains(plan.Commands, "forj make:controller <name>") {
			t.Errorf("%q: primary %q, workflows %v, commands %v", task, plan.WorkflowID, plan.WorkflowIDs, plan.Commands)
		}
	}
}

// TestFrameworkChecksFollowOneBuild keeps verification behind all edits in a multi-topic plan.
func TestFrameworkChecksFollowOneBuild(t *testing.T) {
	for _, task := range []string{"Add a status column to invoices", "Add rate limiting and CSRF protection to the existing route"} {
		plan, ok := Plan(fixtureContext(), PlanRequest{Task: task, App: "marketplace"})
		builds, checks := 0, 0
		for i, step := range plan.Steps {
			if step.Order != i+1 {
				t.Errorf("unexpected step order: %v", step)
			}
			switch step.Action {
			case "forj marketplace build":
				builds++
			case "go test ./...":
				if i != len(plan.Steps)-1 {
					t.Errorf("tests preceded checks: %v", plan.Steps)
				}
			default:
				if builds > 0 {
					checks++
				}
			}
		}
		if !ok || builds != 1 || checks != len(plan.WorkflowIDs) {
			t.Errorf("unexpected plan for %q: %v", task, plan.Steps)
		}
	}
}

// TestSchemaAndHTTPPlanning preserves both requested generators when a table backs a new endpoint.
func TestSchemaAndHTTPPlanning(t *testing.T) {
	ids := ClassifyAll("Create a photos table and add POST /photos")
	if !slices.Contains(ids, "goforj-add-data-resource") || !slices.Contains(ids, "goforj-add-http-route") || slices.Contains(ids, "goforj-add-migration") {
		t.Fatalf("workflows = %v", ids)
	}
}

// TestMigrationAdvice covers both an isolated schema edit and a feature with model generation.
func TestMigrationAdvice(t *testing.T) {
	for _, tc := range []struct {
		task, workflow string
		want           []string
	}{
		{
			"Create a migration for tickets and departments",
			"goforj-add-migration",
			[]string{
				"Create one migration per new table by default",
				"A foreign key alone does not justify a shared migration",
				"migration type's doc comment",
				"parent filename sorts before the child filename",
				"same second sort by name",
				"each column on its own line",
				"blank line between tables",
			},
		},
		{"Add a cascading foreign key on the child table", "goforj-add-migration", []string{"s.AddForeignKey", "References", "SQLite"}},
		{"Add a PostgreSQL check constraint as NOT VALID", "goforj-add-migration", []string{"s.AddCheck", "NotValid()", "s.ValidateConstraint"}},
		{"Build a composite index concurrently", "goforj-add-migration", []string{"Concurrently()", "s.DropIndex"}},
		{"Create a model and migration with a nullable column, a unique index and foreign keys", "goforj-add-data-resource", []string{"Nullable()", "s.UniqueIndex", "schema.ForeignID", "each column on its own line"}},
	} {
		plan, ok := Plan(fixtureContext(), PlanRequest{App: "marketplace", Task: tc.task})
		if !ok || !slices.Contains(plan.WorkflowIDs, tc.workflow) {
			t.Errorf("%q: %v", tc.task, plan.WorkflowIDs)
			continue
		}
		planning := slices.IndexFunc(plan.Steps, func(step PlanStep) bool {
			return step.WorkflowID == tc.workflow && strings.Contains(step.Action, "map foreign keys")
		})
		generation := slices.IndexFunc(plan.Steps, func(step PlanStep) bool {
			return step.WorkflowID == tc.workflow && strings.Contains(step.Action, "make:migration")
		})
		if planning < 0 || planning >= generation {
			t.Errorf("%q must plan foreign keys before generating migrations", tc.task)
		}
		for _, want := range tc.want {
			contains := func(step PlanStep) bool { return step.WorkflowID == tc.workflow && strings.Contains(step.Action, want) }
			if !slices.ContainsFunc(plan.Steps, contains) || !slices.ContainsFunc(plan.Segments, func(segment WorkflowSegment) bool { return slices.ContainsFunc(segment.Steps, contains) }) {
				t.Errorf("%q missing %s", tc.task, want)
			}
		}
	}
}

// TestMigrationValidationPlan covers agents that ask only for verification commands.
func TestMigrationValidationPlan(t *testing.T) {
	for _, task := range []string{"add migration", "create a photos table and model", "add a foreign key"} {
		result := ValidationPlan(fixtureContext(), PlanRequest{App: "marketplace", Task: task})
		if !containsPart(result.Warnings, "s.SQL") || !validationContainsPart(result.Steps, "forj marketplace migrate --dry-run") {
			t.Errorf("%s: %+v", task, result)
		}
	}
	result := ValidationPlan(fixtureContext(), PlanRequest{App: "marketplace", Task: "update a repository method"})
	if containsPart(result.Warnings, "s.SQL") || validationContainsPart(result.Steps, "migrate --dry-run") {
		t.Errorf("unrelated migration advice: %+v", result)
	}
}

// TestDatabasePlanPreservesConfiguration covers both planning and verification entry points.
func TestDatabasePlanPreservesConfiguration(t *testing.T) {
	for _, task := range []string{"add a foreign key", "create a photos table and model", "update a repository method"} {
		req := PlanRequest{App: "marketplace", Task: task}
		plan, ok := Plan(fixtureContext(), req)
		if !ok || !containsPart(plan.Warnings, "DB_DRIVER") {
			t.Errorf("%s missing database guidance in workflow plan", task)
		}
		if !containsPart(ValidationPlan(fixtureContext(), req).Warnings, "DB_DRIVER") {
			t.Errorf("%s missing database guidance in validation plan", task)
		}
	}
}

// TestQueryLayoutPlanning covers agents that request only a plan or a validation checklist.
func TestQueryLayoutPlanning(t *testing.T) {
	for _, task := range []string{"update a repository method", "review an ORM query"} {
		req := PlanRequest{App: "marketplace", Task: task}
		plan, ok := Plan(fixtureContext(), req)
		if !ok || !slices.Contains(plan.Warnings, skills.QueryLayout) {
			t.Errorf("%s missing query layout in workflow plan", task)
		}
		result := ValidationPlan(fixtureContext(), req)
		for _, want := range []string{skills.GoReadabilityReview, skills.QueryLayout} {
			if !slices.Contains(result.Warnings, want) {
				t.Errorf("%s missing validation guidance: %s", task, want)
			}
		}
	}
}

// TestDatabaseReviewGuidance keeps test, review and transaction plans on the configured engine.
func TestDatabaseReviewGuidance(t *testing.T) {
	for _, task := range []string{
		"write tests for MySQL",
		"review an ORM query",
		"debug PostgreSQL migrations",
		"review a migration",
		"verify database settings",
		"add a database transaction across repositories",
		"atomic account transfer",
	} {
		req := PlanRequest{App: "marketplace", Task: task}
		plan, ok := Plan(fixtureContext(), req)
		if !ok || !slices.Contains(plan.Warnings, skills.DatabaseSelection) {
			t.Errorf("%s missing database selection in plan", task)
		}
		checks := ValidationPlan(fixtureContext(), req)
		if !slices.Contains(checks.Warnings, skills.DatabaseSelection) {
			t.Errorf("%s missing database selection in checks", task)
		}
		if containsPart(plan.Commands, "migrate") || validationContainsPart(checks.Steps, "migrate") {
			t.Errorf("%s introduced migration commands", task)
		}
		for _, step := range plan.Steps {
			if strings.Contains(step.Action, "isolated SQLite connections") {
				t.Errorf("%s hardcodes the test engine", task)
			}
		}
	}
	for _, task := range []string{"review a form component", "read docs about MySQL"} {
		req := PlanRequest{App: "marketplace", Task: task}
		plan, _ := Plan(fixtureContext(), req)
		checks := ValidationPlan(fixtureContext(), req)
		if slices.Contains(plan.Warnings, skills.DatabaseSelection) || slices.Contains(checks.Warnings, skills.DatabaseSelection) {
			t.Errorf("%s received unrelated database instructions", task)
		}
	}
}
