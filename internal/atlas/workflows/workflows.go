package workflows

import (
	"context"
	"slices"
	"strings"
	"unicode"

	"goforj.dev/internal/atlas/diagnostics"
	atlasdocs "goforj.dev/internal/atlas/docs"
	"goforj.dev/internal/atlas/project"
	"goforj.dev/internal/atlas/skills"
)

// Inventory contains app-aware project facts used by workflow planning.
type Inventory struct {
	Routes     map[string][]string `json:"routes,omitempty"`
	Schedules  map[string][]string `json:"schedules,omitempty"`
	Commands   map[string][]string `json:"commands,omitempty"`
	Queues     []string            `json:"queues,omitempty"`
	Caches     []string            `json:"caches,omitempty"`
	Disks      []string            `json:"disks,omitempty"`
	EventBuses []string            `json:"event_buses,omitempty"`
	Resources  []ResourceLink      `json:"resources,omitempty"`
}

// Context contains the local project facts used by workflow helpers.
type Context struct {
	Project     project.Project                  `json:"project"`
	Inventory   Inventory                        `json:"inventory,omitempty"`
	Connections []diagnostics.DatabaseConnection `json:"connections,omitempty"`
	Overlays    []string                         `json:"overlays,omitempty"`
}

// PlanRequest asks Atlas for a workflow plan for a task.
type PlanRequest struct {
	Task string `json:"task"`
	App  string `json:"app,omitempty"`
}

// PlanResult describes the framework workflow an agent should follow.
type PlanResult struct {
	WorkflowID   string             `json:"workflow_id"`
	WorkflowIDs  []string           `json:"workflow_ids,omitempty"`
	Segments     []WorkflowSegment  `json:"segments,omitempty"`
	Steps        []PlanStep         `json:"steps,omitempty"`
	App          string             `json:"app"`
	Tools        []string           `json:"tools,omitempty"`
	Commands     []string           `json:"commands,omitempty"`
	Files        []string           `json:"files,omitempty"`
	Ownership    []FilePolicyResult `json:"ownership,omitempty"`
	Docs         []DocReference     `json:"docs,omitempty"`
	Overlays     []string           `json:"overlays,omitempty"`
	Verification []ValidationStep   `json:"verification,omitempty"`
	Warnings     []string           `json:"warnings,omitempty"`
}

// WorkflowSegment preserves one concern inside a compositional application plan.
type WorkflowSegment struct {
	WorkflowID string         `json:"workflow_id"`
	Commands   []string       `json:"commands,omitempty"`
	Files      []string       `json:"files,omitempty"`
	Docs       []DocReference `json:"docs,omitempty"`
	Warnings   []string       `json:"warnings,omitempty"`
	Steps      []PlanStep     `json:"steps,omitempty"`
}

// PlanStep records one ordered prerequisite or implementation action.
type PlanStep struct {
	Order      int    `json:"order"`
	WorkflowID string `json:"workflow_id"`
	Action     string `json:"action"`
	Purpose    string `json:"purpose"`
}

// DocReference points an agent at a focused docs section.
type DocReference struct {
	Path    string `json:"path"`
	Heading string `json:"heading,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// ValidationStep describes one verification command or Atlas inspection.
type ValidationStep struct {
	Command  string `json:"command"`
	Purpose  string `json:"purpose"`
	Required bool   `json:"required"`
}

// RegistrationPoint describes one app-owned registration surface.
type RegistrationPoint struct {
	Kind              string   `json:"kind"`
	App               string   `json:"app"`
	Files             []string `json:"files"`
	ComponentRequired string   `json:"component_required,omitempty"`
}

// RegistrationResult describes registration surfaces for one app.
type RegistrationResult struct {
	App    string              `json:"app"`
	Points []RegistrationPoint `json:"points"`
}

// WireDiagnostic describes a likely Wire failure category and fix.
type WireDiagnostic struct {
	Category     string   `json:"category"`
	Message      string   `json:"message"`
	MissingType  string   `json:"missing_type,omitempty"`
	Consumer     string   `json:"consumer,omitempty"`
	ProviderSet  string   `json:"provider_set,omitempty"`
	LikelyFiles  []string `json:"likely_files,omitempty"`
	SuggestedFix string   `json:"suggested_fix"`
}

// ScenarioGuideResult points agents at verified scenario docs.
type ScenarioGuideResult struct {
	Query     string         `json:"query"`
	Scenarios []DocReference `json:"scenarios"`
}

// ResourceInventory describes named and runtime resources visible to Atlas.
type ResourceInventory struct {
	Apps        []project.App                    `json:"apps"`
	Components  []string                         `json:"components,omitempty"`
	FrontendKit string                           `json:"frontend_kit,omitempty"`
	Routes      map[string][]string              `json:"routes,omitempty"`
	Schedules   map[string][]string              `json:"schedules,omitempty"`
	Commands    map[string][]string              `json:"commands,omitempty"`
	Queues      []string                         `json:"queues,omitempty"`
	Caches      []string                         `json:"caches,omitempty"`
	Disks       []string                         `json:"disks,omitempty"`
	EventBuses  []string                         `json:"event_buses,omitempty"`
	Resources   []ResourceLink                   `json:"resources,omitempty"`
	Databases   []diagnostics.DatabaseConnection `json:"databases,omitempty"`
	Categories  []string                         `json:"categories,omitempty"`
}

// ResourceLink describes a dashboard, app URL, or operator-facing resource.
type ResourceLink struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	URL      string `json:"url,omitempty"`
	Category string `json:"category,omitempty"`
	Source   string `json:"source,omitempty"`
	App      string `json:"app,omitempty"`
	Runtime  string `json:"runtime,omitempty"`
	Health   string `json:"health,omitempty"`
	Auth     string `json:"auth,omitempty"`
	Owner    string `json:"owner,omitempty"`
}

// Plan returns a deterministic workflow plan for a GoForj task.
func Plan(ctx Context, req PlanRequest) (PlanResult, bool) {
	p := ctx.Project.WithDiscoveredDefaults()
	app, ok := p.AppByName(req.App)
	if !ok {
		return PlanResult{}, false
	}
	if nonImplementationWorkflow(req.Task) == "goforj-read-docs" {
		return applicationDocsPlan(app.Name, req.Task), true
	}
	workflowID := Classify(req.Task)
	workflowIDs := ClassifyAll(req.Task)
	scope := makeScope(app)
	scope.searchConfirmed = projectHasSearch(p)
	scope.migrationAdvice = migrationAdvice(strings.ToLower(req.Task))
	scope.frontendKit = p.FrontendKit
	layout := appLayout(app)
	layout.searchConfirmed = scope.searchConfirmed

	result := PlanResult{
		WorkflowID:  workflowID,
		WorkflowIDs: workflowIDs,
		App:         app.Name,
		Files:       mergeWorkflowFiles(workflowIDs, layout),
		Docs:        frameworkDocs(req.Task, mergeWorkflowDocs(workflowIDs)),
		Tools:       mergeWorkflowTools(workflowIDs),
		Overlays:    mergeOverlays(productOverlays(p, req.Task), matchingOverlays(ctx.Overlays, req.Task)),
		Commands:    mergeWorkflowCommands(workflowIDs, scope),
		Warnings:    mergeWorkflowWarnings(workflowIDs),
	}
	result.Warnings = databaseWarnings(result.Warnings, workflowIDs, req.Task)
	if slices.Contains(workflowIDs, "goforj-catalog-search") && !scope.searchConfirmed {
		result.Warnings = append([]string{searchCapabilityWarning}, result.Warnings...)
	}
	result.Segments, result.Steps = workflowSegments(workflowIDs, scope, layout)
	constrainOptionalResourcePlan(&result, scope, "goforj-notification-delivery", "notification", projectHasNotificationComponent(p))
	constrainOptionalResourcePlan(&result, scope, "goforj-feature-rollouts", "feature", projectHasFeatureComponent(p))
	result.Ownership = FilePolicies(FilePolicyRequest{Project: p, Task: req.Task, WorkflowIDs: workflowIDs}, result.Files)
	result.Verification = ValidationPlan(ctx, PlanRequest{Task: req.Task, App: app.Name}).Steps
	return result, true
}

// frontendTask matches explicit UI work without treating words such as build or preview as frontend tasks.
func frontendTask(task string) bool {
	return hasTaskWord(task, "frontend", "ui", "view", "views", "page", "pages", "screen", "screens", "dashboard", "shadcn", "react", "vue", "templ", "htmx")
}

// databaseAppTask distinguishes building a whole App from adding a feature to an existing API.
func databaseAppTask(task string) bool {
	return hasTaskWord(task, "build", "create", "implement") &&
		!containsAny(task, "existing api", "existing app", "existing database") &&
		hasTaskWord(task, "database", "sqlite", "mysql", "postgres", "postgresql") &&
		hasTaskWord(task, "api") && frontendTask(task)
}

// ClassifyAll returns every independently useful workflow present in a broad task.
func ClassifyAll(task string) []string {
	lower := strings.ToLower(task)
	featureTask := isFeatureRolloutTask(lower)
	if id := nonImplementationWorkflow(lower); id != "" {
		return []string{id}
	}
	ids := applicationWorkflows(lower)
	focused := len(ids) != 0
	wholeApp := databaseAppTask(lower)
	if wholeApp {
		// A delivery or rollout workflow can match just one part of a full App brief.
		ids = appendUniqueStrings([]string{"goforj-add-data-resource", "goforj-add-http-route"}, ids...)
	}
	add := func(id string, matched bool) {
		if matched && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	add("goforj-feature-rollouts", featureTask)
	if !focused {
		add("goforj-wire-repair", containsAny(lower, "wire", "missing dependency", "duplicate provider") || featureTask && containsAny(lower, "missing provider", "no provider"))
		add("goforj-add-data-resource", (containsAny(lower, "ormgen", "native orm", "goforj.dev/orm") || containsAny(lower, "database", "repository", "migration", "model", "persistence", "schema") || migrationTopic(lower) || hasTaskWord(lower, "sqlite", "postgresql", "mysql")) && (!catalogSearchTask(lower) || catalogPersistentDataTask(lower)))
		add("goforj-add-http-route", featureTask && featureHTTPConcern(lower) || isNotificationTask(lower) && notificationHTTPConcern(lower) || !featureTask && !isNotificationTask(lower) && containsAny(lower, "route", "controller", "http", "api", "json response", "upload"))
		add("goforj-add-job", containsAny(lower, "job", "queue", "worker", "background"))
		add("goforj-add-event-workflow", containsAny(lower, "event", "subscriber") || hasTaskWord(lower, "publish", "publishes"))
		add("goforj-add-schedule", containsAny(lower, "schedule", "scheduler", "cron", "recurring", "daily") && (!featureTask || containsAny(lower, "cron", "scheduler", "scheduled job", "recurring job", "daily job")))
		add("goforj-add-app-command", appCommandTask(lower))
		add("goforj-debug-runtime", containsAny(lower, "debug", "diagnose", "runtime failure", "investigate logs", "troubleshoot"))
		add("goforj-multi-app-change", containsAny(lower, "named app", "multi-app", "additional app"))
	}
	if wholeApp {
		add("goforj-add-job", hasTaskWord(lower, "background", "worker", "jobs"))
		add("goforj-add-schedule", hasTaskWord(lower, "periodically", "recurring", "scheduled"))
		add("goforj-add-app-command", appCommandTask(lower))
	}
	add("goforj-frontend-change", frontendTask(lower))
	add("goforj-catalog-search", catalogSearchTask(lower))
	add("goforj-add-http-route", newHTTPMethod.MatchString(lower) || catalogSearchEndpoint(lower))
	add("goforj-notification-delivery", isNotificationTask(lower))
	if len(ids) == 0 {
		return []string{Classify(task)}
	}
	return ids
}

// Classify maps task text to a stable GoForj workflow id.
func Classify(task string) string {
	lower := strings.ToLower(task)
	if id := nonImplementationWorkflow(lower); id != "" {
		return id
	}
	if newHTTPMethod.MatchString(lower) || catalogSearchEndpoint(lower) {
		return "goforj-add-http-route"
	}
	if isFeatureRolloutTask(lower) {
		switch {
		case containsAny(lower, "missing provider", "duplicate provider", "no provider", "missing dependency", "wire error", "wire failure", "wire repair"):
			return "goforj-wire-repair"
		case containsAny(lower, "debug", "diagnose", "troubleshoot"):
			return "goforj-debug-runtime"
		case featureHTTPConcern(lower):
			return "goforj-add-http-route"
		default:
			return "goforj-feature-rollouts"
		}
	}
	if ids := applicationWorkflowIDs(lower, true); len(ids) != 0 {
		if databaseAppTask(lower) {
			return "goforj-add-data-resource"
		}
		return ids[0]
	}
	if isNotificationTask(lower) {
		switch {
		case containsAny(lower, "missing provider", "duplicate provider", "no provider", "missing dependency", "wire error", "wire repair"):
			return "goforj-wire-repair"
		case containsAny(lower, "debug", "diagnose", "troubleshoot"):
			return "goforj-debug-runtime"
		case notificationHTTPConcern(lower):
			return "goforj-add-http-route"
		default:
			return "goforj-notification-delivery"
		}
	}

	switch {
	case containsAny(lower, "wire", "provider", "missing dependency", "duplicate provider"):
		return "goforj-wire-repair"
	case containsAny(lower, "named app", "multi-app", "app selection", "selected app"):
		return "goforj-multi-app-change"
	case containsAny(lower, "debug", "runtime", "logs", "logging", "error", "lighthouse", "browser", "metrics"):
		return "goforj-debug-runtime"
	case containsAny(lower, "schedule", "scheduler", "cron", "recurring", "daily") && containsAny(lower, "job", "queue", "worker", "background"):
		return "goforj-add-job-schedule"
	case containsAny(lower, "route", "controller", "http endpoint", "api endpoint", "json response") || catalogSearchEndpoint(lower):
		return "goforj-add-http-route"
	case catalogSearchTask(lower):
		return "goforj-catalog-search"
	case containsAny(lower, "schedule", "scheduler", "cron", "recurring", "daily"):
		return "goforj-add-schedule"
	case isNotificationTask(lower):
		return "goforj-notification-delivery"
	case containsAny(lower, "job", "queue", "worker", "background"):
		return "goforj-add-job"
	case containsAny(lower, "event", "subscriber") || hasTaskWord(lower, "publish", "publishes"):
		return "goforj-add-event-workflow"
	case containsAny(lower, "ormgen", "native orm", "goforj.dev/orm") || containsAny(lower, "database", "repository", "migration", "model", "cache", "storage", "disk") || hasTaskWord(lower, "sqlite", "postgresql", "mysql"):
		return "goforj-add-data-resource"
	case appCommandTask(lower):
		return "goforj-add-app-command"
	case frontendTask(lower):
		return "goforj-frontend-change"
	case containsAny(lower, "validate", "test", "verify", "review"):
		return "goforj-validate-change"
	default:
		return "goforj-add-http-route"
	}
}

// catalogSearchTask separates application indexing needs from ordinary source or documentation lookup.
func catalogSearchTask(task string) bool {
	lower := strings.ToLower(task)
	if containsAny(lower, "search docs", "search the docs", "search documentation", "search source", "search code", "search files", "search logs", "search for wire") {
		return false
	}
	if containsAny(lower, "lexical search", "full-text search", "full text search", "catalog search", "product search", "search index", "search resource", "searchable catalog", "searchable product") {
		return true
	}
	hasSearch := strings.HasPrefix(lower, "search ") || containsAny(lower, " search ", "searchable", "searching", "full text", "full-text", "text matching", "category filter", "facet", "highlight")
	return hasSearch && containsAny(lower, "catalog", "products", "product descriptions", "knowledge base", "support articles")
}

// catalogPersistentDataTask prevents stable pagination or index schema wording from inventing a SQL migration.
func catalogPersistentDataTask(task string) bool {
	for _, word := range strings.FieldsFunc(task, func(value rune) bool { return !unicode.IsLetter(value) && !unicode.IsDigit(value) }) {
		switch word {
		case "database", "repository", "repositories", "migration", "migrations", "table", "tables":
			return true
		}
	}
	return false
}

// projectHasSearch confirms framework capability only from explicit discovered component metadata.
func projectHasSearch(p project.Project) bool {
	for _, component := range p.Components {
		if strings.EqualFold(strings.TrimSpace(component), "search") {
			return true
		}
	}
	return false
}

// searchCapabilityWarning keeps unreleased or unavailable resource support conditional on local CLI evidence.
const searchCapabilityWarning = "Search support is not established by this Project's component metadata. Inspect local CLI generate --help before enabling Search or generating resource files; use existing application-owned package composition if the CLI lacks this capability."

// catalogSearchEndpoint composes HTTP work only when the task exposes application search behavior.
func catalogSearchEndpoint(task string) bool {
	return catalogSearchTask(task) && strings.Contains(task, "endpoint") && !containsAny(task, "backend endpoint", "meilisearch endpoint", "search server endpoint")
}

// RegistrationPoints returns app-owned registration surfaces for one app.
func RegistrationPoints(p project.Project, appName string) (RegistrationResult, bool) {
	app, ok := p.WithDiscoveredDefaults().AppByName(appName)
	if !ok {
		return RegistrationResult{}, false
	}
	layout := appLayout(app)
	return RegistrationResult{
		App: app.Name,
		Points: []RegistrationPoint{
			{Kind: "routes", App: app.Name, Files: []string{layout.composition + "/routes.go", layout.wire + "/inject_http_controllers_app.go"}, ComponentRequired: "web-api"},
			{Kind: "commands", App: app.Name, Files: []string{layout.composition + "/commands.go", layout.wire + "/inject_cmd_app.go"}, ComponentRequired: "cli"},
			{Kind: "jobs", App: app.Name, Files: []string{layout.wire + "/inject_jobs_app.go"}, ComponentRequired: "jobs"},
			{Kind: "schedules", App: app.Name, Files: []string{layout.composition + "/schedules.go", layout.wire + "/inject_schedules_app.go"}, ComponentRequired: "scheduler"},
			{Kind: "subscribers", App: app.Name, Files: []string{layout.composition + "/lifecycle.go", layout.wire + "/inject_subscribers_app.go"}, ComponentRequired: "events"},
			{Kind: "services", App: app.Name, Files: []string{layout.wire + "/inject_services_app.go"}},
			{Kind: "models", App: app.Name, Files: []string{"internal/<package>/queries_gen.go", layout.wire + "/inject_services_app.go"}, ComponentRequired: "database"},
		},
	}, true
}

// ValidationResult describes the checks Atlas recommends for a task.
type ValidationResult struct {
	App      string           `json:"app"`
	Steps    []ValidationStep `json:"steps"`
	Warnings []string         `json:"warnings,omitempty"`
}

// ValidationPlan returns task-aware verification commands.
func ValidationPlan(ctx Context, req PlanRequest) ValidationResult {
	p := ctx.Project.WithDiscoveredDefaults()
	app, _ := p.AppByName(req.App)
	if nonImplementationWorkflow(req.Task) == "goforj-read-docs" {
		return ValidationResult{App: app.Name}
	}
	workflowID := Classify(req.Task)
	workflowIDs := ClassifyAll(req.Task)
	scope := makeScope(app)
	steps := []ValidationStep{
		{Command: "go test ./...", Purpose: "run Project tests", Required: true},
		{Command: "test -z \"$(gofmt -l $(find . -type f -name '*.go' -not -path './vendor/*'))\"", Purpose: "reject unformatted Go source before accepting the change", Required: true},
		{Command: scope.build, Purpose: "refresh generated code, Wire, API index, and binary", Required: true},
	}
	if _, applicationOwned := applicationWorkflowDefinitions[workflowID]; applicationOwned {
		steps = []ValidationStep{steps[1], steps[2], steps[0]}
	}
	switch workflowID {
	case "goforj-add-http-route":
		steps = append(steps, ValidationStep{Command: scope.command("route:list"), Purpose: "confirm the route is registered", Required: true})
	case "goforj-add-app-command":
		steps = append(steps, ValidationStep{Command: "Atlas command-list", Purpose: "confirm the command is registered for the selected app", Required: true})
	case "goforj-add-job":
		steps = append(steps, ValidationStep{Command: scope.command("worker"), Purpose: "smoke worker startup when jobs are enabled", Required: false})
	case "goforj-add-job-schedule":
		steps = append(steps,
			ValidationStep{Command: "Atlas schedule-list", Purpose: "confirm the schedule is registered for the selected app", Required: true},
			ValidationStep{Command: scope.command("worker"), Purpose: "smoke worker startup for the scheduled durable job", Required: false},
		)
	case "goforj-add-schedule":
		steps = append(steps, ValidationStep{Command: "Atlas schedule-list", Purpose: "confirm the schedule is registered for the selected app", Required: true})
	case "goforj-debug-runtime":
		steps = append(steps, ValidationStep{Command: "Atlas read-log-entries and last-error", Purpose: "inspect recent runtime failures before guessing", Required: true})
	}
	warnings := databaseWarnings([]string{skills.GoReadabilityReview}, workflowIDs, req.Task)
	if slices.Contains(workflowIDs, "goforj-add-http-route") {
		warnings = append(warnings, skills.HTTPValidationReview)
	}
	if slices.Contains(workflowIDs, "goforj-add-data-resource") {
		warnings = append(warnings, skills.DataAccessReview, "Verify forj make:model preserves custom query methods on rerun. Test transaction rollback using the callback session.")
	}
	if slices.Contains(workflowIDs, "goforj-add-migration") || (slices.Contains(workflowIDs, "goforj-add-data-resource") && migrationTopic(strings.ToLower(req.Task))) {
		warnings = append(warnings, "Check Up and Down against goforj-migrations and go doc goforj.dev/schema.Editor. Use the DSL for every supported step. Explain the missing capability above each s.SQL call. Test rollback with existing rows on an isolated database."+migrationAdvice(strings.ToLower(req.Task)))
		steps = append(steps, ValidationStep{Command: scope.command("migrate --dry-run"), Purpose: "preview the migration after confirming the intended App and development connection"})
	}
	return ValidationResult{App: app.Name, Steps: steps, Warnings: warnings}
}

// DiagnoseWire classifies common Wire error output.
func DiagnoseWire(output string) []WireDiagnostic {
	lower := strings.ToLower(output)
	files := []string{"app/wire/inject_services_app.go", "app/wire/inject_http_controllers_app.go", "app/wire/inject_cmd_app.go", "app/wire/inject_jobs_app.go", "app/wire/inject_schedules_app.go"}
	switch {
	case containsAny(lower, "no provider found", "missing provider"):
		return []WireDiagnostic{enrichWireDiagnostic(output, WireDiagnostic{Category: "missing-provider", Message: "Wire cannot construct a required dependency.", LikelyFiles: files, SuggestedFix: "Add the constructor or provider function to the most specific app Wire set that owns the dependency."})}
	case containsAny(lower, "multiple bindings", "multiple providers", "duplicate provider"):
		return []WireDiagnostic{enrichWireDiagnostic(output, WireDiagnostic{Category: "duplicate-provider", Message: "Wire found more than one provider for the same type.", LikelyFiles: files, SuggestedFix: "Remove the duplicate provider or introduce a domain-specific adapter type so the graph is unambiguous."})}
	case containsAny(lower, "does not implement", "cannot use", "wrong type"):
		return []WireDiagnostic{enrichWireDiagnostic(output, WireDiagnostic{Category: "type-mismatch", Message: "A provider returns a type that does not match the consumer boundary.", LikelyFiles: files, SuggestedFix: "Align the constructor parameter, provider return type, or Wire interface binding."})}
	case containsAny(lower, "wire_gen.go", "stale"):
		return []WireDiagnostic{enrichWireDiagnostic(output, WireDiagnostic{Category: "stale-generated-output", Message: "Generated Wire output may be stale.", LikelyFiles: []string{"app/wire/wire_gen.go"}, SuggestedFix: "Run forj build and do not edit wire_gen.go by hand."})}
	default:
		return []WireDiagnostic{enrichWireDiagnostic(output, WireDiagnostic{Category: "unknown", Message: "The Wire error did not match a known Atlas category.", LikelyFiles: files, SuggestedFix: "Read the provider chain from the first missing or duplicate type and fix the owning app Wire set."})}
	}
}

// ScenarioGuide returns verified scenario references relevant to a query.
func ScenarioGuide(ctx context.Context, provider atlasdocs.Provider, query string) (ScenarioGuideResult, error) {
	workflowIDs := ClassifyAll(query)
	var refs []DocReference
	for _, ref := range workflowScenarioRefs(workflowIDs) {
		_, found, err := atlasdocs.ReadSection(ctx, provider, ref.Path, ref.Heading, 1)
		if err != nil {
			return ScenarioGuideResult{}, err
		}
		if found {
			refs = append(refs, ref)
		}
	}
	if len(refs) == 0 {
		results, err := atlasdocs.Search(ctx, provider, atlasdocs.SearchOptions{Query: query, Limit: 5, TokenLimit: 40})
		if err != nil {
			return ScenarioGuideResult{}, err
		}
		for _, result := range results {
			if strings.HasPrefix(result.Path, "scenarios/") || result.Path == "cookbook.md" {
				refs = append(refs, DocReference{Path: result.Path, Heading: result.Heading, Reason: result.Snippet})
			}
		}
	}
	return ScenarioGuideResult{Query: query, Scenarios: refs}, nil
}

// Resources returns project resources visible to Atlas planning.
func Resources(ctx Context) ResourceInventory {
	p := ctx.Project.WithDiscoveredDefaults()
	categories := []string{"apps"}
	if len(ctx.Inventory.Routes) > 0 {
		categories = append(categories, "routes")
	}
	if len(ctx.Inventory.Commands) > 0 {
		categories = append(categories, "commands")
	}
	if len(ctx.Inventory.Schedules) > 0 {
		categories = append(categories, "schedules")
	}
	if len(ctx.Connections) > 0 {
		categories = append(categories, "databases")
	}
	if len(ctx.Inventory.Queues) > 0 {
		categories = append(categories, "queues")
	}
	if len(ctx.Inventory.Caches) > 0 {
		categories = append(categories, "caches")
	}
	if len(ctx.Inventory.Disks) > 0 {
		categories = append(categories, "disks")
	}
	if len(ctx.Inventory.EventBuses) > 0 {
		categories = append(categories, "event_buses")
	}
	if len(ctx.Inventory.Resources) > 0 {
		categories = append(categories, "resources")
	}
	return ResourceInventory{
		Apps:        p.Apps,
		Components:  append([]string(nil), p.Components...),
		FrontendKit: p.FrontendKit,
		Routes:      cloneMap(ctx.Inventory.Routes),
		Schedules:   cloneMap(ctx.Inventory.Schedules),
		Commands:    cloneMap(ctx.Inventory.Commands),
		Queues:      append([]string(nil), ctx.Inventory.Queues...),
		Caches:      append([]string(nil), ctx.Inventory.Caches...),
		Disks:       append([]string(nil), ctx.Inventory.Disks...),
		EventBuses:  append([]string(nil), ctx.Inventory.EventBuses...),
		Resources:   append([]ResourceLink(nil), ctx.Inventory.Resources...),
		Databases:   append([]diagnostics.DatabaseConnection(nil), ctx.Connections...),
		Categories:  categories,
	}
}

// modelCommand uses the owning App's maker prefix for typed model generation.
func (s appScope) modelCommand() string {
	return strings.Replace(s.make, "*", "model <table> --package <package>", 1)
}

type appScope struct {
	frontendKit     string
	migrationAdvice string
	searchConfirmed bool
	make            string
	build           string
	prefix          string
}

type layout struct {
	searchConfirmed bool
	composition     string
	wire            string
}

// makeScope selects the command prefix for the default or named App.
func makeScope(app project.App) appScope {
	if app.Name == "" || app.Default || app.Name == project.DefaultAppName {
		return appScope{make: "forj make:*", build: "forj build"}
	}
	return appScope{make: "forj " + app.Name + " make:*", build: "forj " + app.Name + " build", prefix: "forj " + app.Name + " "}
}

// command formats a CLI invocation in the selected App's scope.
func (s appScope) command(name string) string {
	if s.prefix == "" {
		return "forj " + name
	}
	return s.prefix + name
}

// appLayout locates the composition directory for the selected App.
func appLayout(app project.App) layout {
	if app.Name == "" || app.Default || app.Name == project.DefaultAppName {
		return layout{composition: "app", wire: "app/wire"}
	}
	return layout{composition: "app/" + app.Name, wire: "app/" + app.Name + "/wire"}
}

// workflowCommands selects CLI actions appropriate to the requested workflow and App.
func workflowCommands(workflowID string, scope appScope) []string {
	if commands, ok := applicationWorkflowCommands(workflowID, scope); ok {
		return commands
	}
	switch workflowID {
	case "goforj-catalog-search":
		if !scope.searchConfirmed {
			return []string{scope.command("generate --help"), scope.build}
		}
		return []string{scope.command("generate --search"), scope.build}
	case "goforj-feature-rollouts":
		return []string{scope.command("generate --feature"), scope.build}
	case "goforj-add-http-route":
		return []string{strings.Replace(scope.make, "*", "controller <name>", 1), scope.build, scope.command("route:list")}
	case "goforj-add-app-command":
		return []string{strings.Replace(scope.make, "*", "command <name>", 1), scope.build}
	case "goforj-add-job":
		return []string{strings.Replace(scope.make, "*", "job <name>", 1), scope.build, scope.command("worker")}
	case "goforj-add-job-schedule":
		return []string{strings.Replace(scope.make, "*", "job <name>", 1), strings.Replace(scope.make, "*", "schedule <name> --every <duration>", 1), scope.build, scope.command("worker")}
	case "goforj-add-schedule":
		return []string{strings.Replace(scope.make, "*", "schedule <name> --every <duration>", 1), scope.build}
	case "goforj-add-event-workflow":
		return []string{strings.Replace(scope.make, "*", "event <name>", 1), strings.Replace(scope.make, "*", "subscriber <name>", 1), scope.build}
	case "goforj-add-data-resource":
		return []string{strings.Replace(scope.make, "*", "migration <name>", 1), scope.command("migrate --dry-run"), scope.command("migrate"), "Atlas database-schema", scope.modelCommand(), scope.build}
	case "goforj-frontend-change":
		return []string{scope.build}
	default:
		return []string{scope.build}
	}
}

// workflowFiles identifies the implementation and registration files relevant to a workflow.
func workflowFiles(workflowID string, layout layout) []string {
	if files, ok := applicationWorkflowFiles(workflowID, layout); ok {
		return files
	}
	switch workflowID {
	case "goforj-catalog-search":
		if !layout.searchConfirmed {
			return []string{"internal/<domain>/service.go", "internal/<domain>/service_test.go"}
		}
		return []string{".goforj.yml", ".env", layout.composition + "/search.go", "internal/resources/searches/manager_gen.go", "internal/resources/searches/accessors_gen.go", "internal/<domain>/service.go", "internal/<domain>/service_test.go", layout.wire + "/inject_services_app.go"}
	case "goforj-feature-rollouts":
		return []string{".goforj.yml", ".env", "internal/resources/features/manager_gen.go", "internal/resources/features/accessors_gen.go", "internal/<domain>/service.go", "internal/<domain>/service_test.go", layout.wire + "/inject_services_app.go"}
	case "goforj-add-http-route":
		return []string{"internal/<domain>/controller.go", "internal/<domain>/service.go", layout.composition + "/routes.go", layout.wire + "/inject_http_controllers_app.go", layout.wire + "/inject_services_app.go"}
	case "goforj-add-app-command":
		return []string{"internal/<domain>/<name>_cmd.go", layout.composition + "/commands.go", layout.wire + "/inject_cmd_app.go", layout.wire + "/inject_services_app.go"}
	case "goforj-add-job":
		return []string{"internal/<domain>/<name>_job.go", layout.wire + "/inject_jobs_app.go"}
	case "goforj-add-job-schedule":
		return []string{"internal/<domain>/<name>_job.go", "internal/<domain>/<name>_schedule.go", layout.composition + "/schedules.go", layout.wire + "/inject_jobs_app.go", layout.wire + "/inject_schedules_app.go"}
	case "goforj-add-schedule":
		return []string{"internal/<domain>/<name>_schedule.go", layout.composition + "/schedules.go", layout.wire + "/inject_schedules_app.go"}
	case "goforj-add-event-workflow":
		return []string{"internal/<domain>/<name>_event.go", "internal/<domain>/<name>_subscriber.go", layout.composition + "/lifecycle.go", layout.wire + "/inject_subscribers_app.go"}
	case "goforj-add-data-resource":
		return []string{"migrations/<app>/<connection>/", "internal/<package>/<model>.go", "internal/<package>/queries_gen.go", layout.wire + "/inject_services_app.go"}
	case "goforj-frontend-change":
		return []string{"cmd/<app>/frontend/"}
	case "goforj-wire-repair":
		return []string{layout.wire + "/inject_services_app.go", layout.wire + "/inject_http_controllers_app.go", layout.wire + "/inject_cmd_app.go", layout.wire + "/inject_jobs_app.go", layout.wire + "/inject_schedules_app.go"}
	default:
		return []string{layout.composition, layout.wire, "internal"}
	}
}

// workflowTools selects the MCP tools that can verify or inform a workflow.
func workflowTools(workflowID string) []string {
	tools := []string{"application-info", "project-layout", "workflow-plan", "registration-points", "docs-section-pack", "generated-file-policy", "validation-plan"}
	switch workflowID {
	case "goforj-catalog-search":
		return append(tools, "resource-inventory", "scenario-guide")
	case "goforj-feature-rollouts", "goforj-notification-delivery":
		return append(tools, "resource-inventory", "scenario-guide", "version-alignment")
	case "goforj-add-http-route":
		return append(tools, "route-list", "resource-inventory")
	case "goforj-add-app-command":
		return append(tools, "command-list")
	case "goforj-add-job":
		return append(tools, "scenario-guide", "resource-inventory")
	case "goforj-add-job-schedule":
		return append(tools, "scenario-guide", "schedule-list", "resource-inventory")
	case "goforj-add-schedule":
		return append(tools, "schedule-list")
	case "goforj-add-event-workflow":
		return append(tools, "scenario-guide")
	case "goforj-add-data-resource", "goforj-add-migration":
		return append(tools, "database-connections", "database-schema", "resource-inventory")
	case "goforj-frontend-change":
		return append(tools, "resource-inventory")
	case "goforj-wire-repair":
		return append(tools, "wire-diagnostics")
	case "goforj-debug-runtime":
		return append(tools, "read-log-entries", "last-error", "get-absolute-url", "browser-logs", "metrics-metadata", "resource-inventory")
	default:
		return tools
	}
}

// workflowDocs selects documentation references for the workflow.
func workflowDocs(workflowID string) []DocReference {
	if refs := WorkflowDocsMap[workflowID]; len(refs) > 0 {
		return append([]DocReference(nil), refs...)
	}
	return []DocReference{{Path: "reference/make-commands.md", Heading: "Choose a Command or Workflow"}}
}

// databaseWarnings also covers test and review requests that bypass implementation workflows.
// Keep these hints separate from classification so a review never schedules a migration.
func databaseWarnings(warnings, workflows []string, task string) []string {
	task = strings.ToLower(task)
	query := slices.Contains(workflows, "goforj-add-data-resource") ||
		slices.Contains(workflows, "goforj-add-database-transaction") ||
		isDatabaseTransactionTask(task) || hasTaskWord(task, "orm", "ormgen")
	if query || slices.Contains(workflows, "goforj-add-migration") ||
		hasTaskWord(task, "database", "databases", "migration", "migrations", "sql", "mysql", "mariadb", "postgres", "postgresql", "sqlite") {
		warnings = appendUniqueStrings(warnings, skills.DatabaseSelection)
	}
	if query {
		warnings = appendUniqueStrings(warnings, skills.QueryLayout)
	}
	return warnings
}

// workflowWarnings identifies mistakes relevant to the selected task.
func workflowWarnings(workflowID string) []string {
	if definition, ok := applicationWorkflowDefinitions[workflowID]; ok && len(definition.warnings) != 0 {
		return append([]string(nil), definition.warnings...)
	}
	switch workflowID {
	case "goforj-add-database-transaction":
		return []string{skills.DatabaseSelection, skills.QueryLayout}
	case "goforj-add-http-route":
		return []string{skills.HTTPValidation}
	case "goforj-validate-change":
		return []string{skills.GoReadabilityReview, skills.HTTPValidationReview}
	case "goforj-catalog-search":
		return []string{"Read goforj-catalog-search before choosing lexical search; preserve the database as durable truth.", "Declare App-owned schemas, provision explicitly before initialization, and reuse generated named accessors; do not invent make:search.", "Wait for mutation visibility and inspect terminal outcomes; highlights remain untrusted text."}
	case "goforj-feature-rollouts":
		return []string{"Read goforj-feature-rollouts and verify the pinned GoForj version supports the optional feature component before enabling or generating it.", "Configure evaluator resources with FEATURE_* settings; flag names remain dynamic source definitions, and App lifecycle owns initial loading and refresh.", "Use Enabled for ordinary boolean checks. Capture Snapshot() before targeting when related decisions must share one configuration revision and evaluation time; For(target) alone does not freeze configuration, and flags do not replace authorization."}
	case "goforj-add-job":
		return []string{"Keep queue payloads small and typed.", "Delegate business behavior to services from the job handler."}
	case "goforj-add-job-schedule":
		return []string{"Use the schedule to dispatch durable queue work instead of doing long-running work inline.", "Keep the job payload small and typed."}
	case "goforj-add-schedule":
		return []string{skills.ScheduleDesign, "Schedules are not durable queues.", "Do not hide production schedules behind anonymous callbacks."}
	case "goforj-wire-repair":
		return []string{"Do not edit wire_gen.go by hand.", "Do not add nil guards around required constructor dependencies."}
	case "goforj-debug-runtime":
		return []string{"Inspect app/runtime identity and recent logs before changing code."}
	case "goforj-add-data-resource":
		return []string{
			skills.DatabaseSelection,
			skills.QueryLayout,
			skills.DataAccessReview,
			"Use the schema DSL for supported operations. Reserve s.SQL for unsupported changes. Scope migration previews and writes to the intended development database.",
			"Generate persisted models and typed queries with make:model. If the table does not exist, create and apply its migration first.",
			"Use domain-native table names. Do not add a project-name prefix unless an existing schema or explicit requirement requires it.",
			"Extend ModelQuery types beside their models and inject orm.DB into application services.",
		}
	default:
		return nil
	}
}

// workflowScenarioRefs returns verified scenarios in workflow order before fuzzy search can introduce unrelated results.
func workflowScenarioRefs(workflowIDs []string) []DocReference {
	refs := []DocReference{}
	for _, workflowID := range workflowIDs {
		var candidates []DocReference
		switch workflowID {
		case "goforj-add-data-resource":
			candidates = []DocReference{{Path: "scenarios/create-user-model.md", Heading: "What You Will Build"}, {Path: "scenarios/create-photo-data-resource.md", Heading: "Starting State"}, {Path: "scenarios/user-post-relationships.md", Heading: "What You Will Build"}, {Path: "cookbook.md", Heading: "Data"}}
		case "goforj-add-http-route":
			candidates = []DocReference{{Path: "scenarios/json-api-route.md", Heading: "What You Will Build"}, {Path: "cookbook.md", Heading: "HTTP"}}
		case "goforj-add-job":
			candidates = []DocReference{{Path: "scenarios/reports-generate-job.md", Heading: "What You Will Build"}, {Path: "cookbook.md", Heading: "Background Work"}}
		case "goforj-add-event-workflow":
			candidates = []DocReference{{Path: "scenarios/users-created-event.md", Heading: "What You Will Build"}, {Path: "cookbook.md", Heading: "Background Work"}}
		case "goforj-add-schedule":
			candidates = []DocReference{{Path: "scenarios/reports-daily-schedule.md", Heading: "What You Will Build"}, {Path: "cookbook.md", Heading: "Background Work"}}
		case "goforj-debug-runtime":
			candidates = []DocReference{{Path: "scenarios/runtime-observability.md", Heading: "What You Will Observe"}, {Path: "cookbook.md", Heading: "Operations"}}
		}
		for _, candidate := range candidates {
			if !docRefsContain(refs, candidate.Path) {
				refs = append(refs, candidate)
			}
		}
	}
	return refs
}

// mergeWorkflowFiles keeps a broad plan flat and deduplicated while segments retain concern boundaries.
func mergeWorkflowFiles(workflowIDs []string, layout layout) []string {
	values := []string{}
	for _, workflowID := range workflowIDs {
		values = appendUniqueStrings(values, workflowFiles(workflowID, layout)...)
	}
	return values
}

// mergeWorkflowDocs keeps docs in workflow order without repeating shared references.
func mergeWorkflowDocs(workflowIDs []string) []DocReference {
	refs := []DocReference{}
	for _, workflowID := range workflowIDs {
		for _, ref := range workflowDocs(workflowID) {
			if !docRefsContainSection(refs, ref) {
				refs = append(refs, ref)
			}
		}
	}
	return refs
}

// mergeWorkflowTools keeps tool selection stable for deterministic agent plans.
func mergeWorkflowTools(workflowIDs []string) []string {
	values := []string{}
	for _, workflowID := range workflowIDs {
		values = appendUniqueStrings(values, workflowTools(workflowID)...)
	}
	return values
}

// mergeWorkflowCommands preserves prerequisite order and runs shared build commands once.
func mergeWorkflowCommands(workflowIDs []string, scope appScope) []string {
	values := []string{}
	postBuild := []string{}
	buildRequired := false
	for _, workflowID := range workflowIDs {
		for _, command := range workflowCommands(workflowID, scope) {
			if command == scope.build {
				buildRequired = true
				continue
			}
			if isPostBuildCommand(command) {
				postBuild = appendUniqueStrings(postBuild, command)
				continue
			}
			values = appendUniqueStrings(values, command)
		}
	}
	if buildRequired {
		values = append(values, scope.build)
	}
	return append(values, postBuild...)
}

// mergeWorkflowWarnings retains each workflow's guardrails without duplicating common advice.
func mergeWorkflowWarnings(workflowIDs []string) []string {
	values := []string{}
	for _, workflowID := range workflowIDs {
		values = appendUniqueStrings(values, workflowWarnings(workflowID)...)
	}
	if slices.Contains(workflowIDs, "goforj-add-job") && slices.Contains(workflowIDs, "goforj-add-schedule") {
		values = appendUniqueStrings(values, workflowWarnings("goforj-add-job-schedule")...)
	}
	return values
}

// workflowSegments gives broad tasks explicit concern boundaries and one global ordered step list.
func workflowSegments(workflowIDs []string, scope appScope, layout layout) ([]WorkflowSegment, []PlanStep) {
	segments := make([]WorkflowSegment, 0, len(workflowIDs))
	steps := []PlanStep{}
	var checks, postBuild []PlanStep
	for _, workflowID := range workflowIDs {
		segmentSteps := workflowSteps(workflowID, scope)
		keptSteps := segmentSteps[:0]
		// Defer each segment's checks until all changes share one regenerated App.
		afterBuild := false
		for _, step := range segmentSteps {
			if step.Action == scope.build {
				afterBuild = true
				continue
			}
			if isPostBuildCommand(step.Action) {
				postBuild = appendUniquePostBuildStep(postBuild, step)
				continue
			}
			if afterBuild {
				checks = appendUniquePostBuildStep(checks, step)
				continue
			}
			keptSteps = append(keptSteps, step)
		}
		segmentSteps = keptSteps
		for index := range segmentSteps {
			segmentSteps[index].Order = len(steps) + index + 1
		}
		steps = append(steps, segmentSteps...)
		warnings := workflowWarnings(workflowID)
		if workflowID == "goforj-catalog-search" && !scope.searchConfirmed {
			warnings = append([]string{searchCapabilityWarning}, warnings...)
		}
		segments = append(segments, WorkflowSegment{
			WorkflowID: workflowID,
			Commands:   workflowCommands(workflowID, scope),
			Files:      workflowFiles(workflowID, layout),
			Docs:       workflowDocs(workflowID),
			Warnings:   warnings,
			Steps:      segmentSteps,
		})
	}
	steps = append(steps, PlanStep{Order: len(steps) + 1, WorkflowID: "goforj-validate-change", Action: scope.build, Purpose: "regenerate shared outputs and verify the complete App after all workflow segments"})
	for _, step := range append(checks, postBuild...) {
		step.Order = len(steps) + 1
		steps = append(steps, step)
	}
	return segments, steps
}

// workflowSteps makes data prerequisites explicit while other workflows preserve their command order.
func workflowSteps(workflowID string, scope appScope) []PlanStep {
	if steps, ok := applicationWorkflowSteps(workflowID, scope); ok {
		return steps
	}
	if workflowID == "goforj-frontend-change" {
		if name, guidance := skills.StarterKitGuidance(scope.frontendKit); name != "" {
			return []PlanStep{{WorkflowID: workflowID, Action: "Read " + name + " when available. " + guidance, Purpose: "choose the UI approach before building screens"}}
		}
	}
	if workflowID == "goforj-catalog-search" {
		if !scope.searchConfirmed {
			return []PlanStep{
				{WorkflowID: workflowID, Action: scope.command("generate --help"), Purpose: searchCapabilityWarning},
				{WorkflowID: workflowID, Action: "after confirming support, enable Search for the selected App in .goforj.yml, run forj render from the Project root, then request a new workflow plan", Purpose: "render App composition before generating accessors"},
			}
		}
		return []PlanStep{
			{WorkflowID: workflowID, Action: "if Search is disabled for the selected App, enable it in .goforj.yml and run forj render from the Project root", Purpose: "render the App schema entrypoint and Wire providers before generating accessors"},
			{WorkflowID: workflowID, Action: "declare SearchDefinitions() and named SEARCH_<NAME> backend settings", Purpose: "keep domain schema in Go and deployment configuration in the environment"},
			{WorkflowID: workflowID, Action: scope.command("generate --search"), Purpose: "generate named portable index accessors"},
			{WorkflowID: workflowID, Action: "provision schemas through an App-owned standalone bootstrap", Purpose: "prepare existing schema before the App graph validates it"},
			{WorkflowID: workflowID, Action: "register the service constructor in the owning App service Wire set (inject_services_app.go), inject *searches.Manager, and select its configured named index once; leave generated manager construction and cleanup to the framework", Purpose: "keep backend construction outside application behavior"},
		}
	}

	if workflowID == "goforj-feature-rollouts" {
		return []PlanStep{
			{WorkflowID: workflowID, Action: "if feature is disabled for the selected App, enable it in .goforj.yml and run forj render from the Project root", Purpose: "render the App Wire providers before generating accessors"},
			{WorkflowID: workflowID, Action: "declare FEATURE_* evaluator resources in .env and the owning App overlay", Purpose: "separate configured evaluators from dynamic flag names"},
			{WorkflowID: workflowID, Action: scope.command("generate --feature"), Purpose: "generate the manager and typed evaluator accessors"},
			{WorkflowID: workflowID, Action: "register the service constructor in the owning App service Wire set (inject_services_app.go), inject *features.Manager, and select its configured named evaluator once; leave generated manager construction and cleanup to the framework; use Enabled for ordinary checks or Snapshot() for related decisions requiring consistency", Purpose: "match the task's targeting and consistency requirements"},
		}
	}
	if workflowID == "goforj-add-app-command" {
		return []PlanStep{
			{WorkflowID: workflowID, Action: strings.Replace(scope.make, "*", "command <name>", 1), Purpose: "register the command with the owning App"},
			{WorkflowID: workflowID, Action: "bind cmd.Arg and cmd.Flag fields in Define and pass the Run context to the injected service", Purpose: "keep parsing and application behavior separate"},
			{WorkflowID: workflowID, Action: "register the service constructor in inject_services_app.go and accept it in the command constructor", Purpose: "let Wire supply dependencies during the App build"},
		}
	}
	if workflowID == "goforj-add-data-resource" {
		steps := []PlanStep{
			{WorkflowID: workflowID, Action: skills.MigrationPlan, Purpose: "choose migration boundaries and rollback order"},
			{WorkflowID: workflowID, Action: strings.Replace(scope.make, "*", "migration <name>", 1), Purpose: "create the Go migration for the App and connection"},
			{WorkflowID: workflowID, Action: "use the schema.Editor DSL in Up and Down (s.CreateTable and s.DropTable for a new table, s.AddColumn and s.DropColumn for a column, s.Index and s.DropIndex for an index)." + scope.migrationAdvice, Purpose: "reserve s.SQL for operations the DSL cannot express"},
			{WorkflowID: workflowID, Action: scope.command("migrate --dry-run"), Purpose: "confirm the intended App and connection before applying pending migrations"},
			{WorkflowID: workflowID, Action: scope.command("migrate"), Purpose: "apply the schema before model introspection"},
			{WorkflowID: workflowID, Action: "Atlas database-schema", Purpose: "inspect the applied table and confirm its columns"},
		}
		return append(steps,
			PlanStep{WorkflowID: workflowID, Action: scope.modelCommand(), Purpose: "derive typed queries from the default database and its foreign keys"},
			PlanStep{WorkflowID: workflowID, Action: skills.ModelPreparation, Purpose: "confirm the generated API before implementing services"},
			PlanStep{WorkflowID: workflowID, Action: "extend PostQuery in post.go and inject orm.DB into the service", Purpose: "compose db.Query[blog.Post]() in application services"})
	}
	commands := workflowCommands(workflowID, scope)
	steps := make([]PlanStep, 0, len(commands))
	for _, command := range commands {
		if command == scope.build {
			continue
		}
		steps = append(steps, PlanStep{WorkflowID: workflowID, Action: command, Purpose: "complete the " + workflowID + " workflow"})
	}
	return steps
}

// appendUniqueStrings adds values once while preserving their first-seen order.
func appendUniqueStrings(existing []string, values ...string) []string {
	for _, value := range values {
		if !slices.Contains(existing, value) {
			existing = append(existing, value)
		}
	}
	return existing
}

// isPostBuildCommand keeps runtime and registration inspection behind the shared generation pass.
func isPostBuildCommand(command string) bool {
	return strings.HasSuffix(command, "route:list") || strings.HasSuffix(command, " worker") || command == "forj worker" || command == "go test ./..."
}

// containsAny checks a task for the terms used to select workflow guidance.
func containsAny(value string, needles ...string) bool {
	for _, needle := range needles {
		if strings.Contains(value, needle) {
			return true
		}
	}
	return false
}

// cloneMap copies planning inputs so subsequent edits cannot change the source map.
func cloneMap(values map[string][]string) map[string][]string {
	if len(values) == 0 {
		return nil
	}
	out := make(map[string][]string, len(values))
	for key, value := range values {
		out[key] = append([]string(nil), value...)
	}
	return out
}

// isFeatureRolloutTask recognizes evaluator and targeting concerns before generic feature development vocabulary.
func isFeatureRolloutTask(task string) bool {
	if containsAny(task, "feature flag", "feature-flag", "flag resource", "feature evaluator", "flag evaluator", "generate --feature", "internal/resources/features", "feature_") {
		return true
	}
	if strings.Contains(task, "feature resource") && !hasTaskWord(task, "frontend", "ui", "react", "vue") && !strings.Contains(task, "feature-local") {
		return true
	}
	return containsAny(task, "rollout", "roll out", "roll-out") && containsAny(task, "tenant", "target", "stable", "percentage", "bucket", "checkout")
}

// featureHTTPConcern keeps flag API discussions separate from an explicitly requested HTTP transport.
func featureHTTPConcern(task string) bool {
	return containsAny(task, "route", "controller", "http endpoint", "api endpoint", "http api", "json response", "upload")
}

// appCommandTask recognizes a requested invocation even when the user never says "command".
func appCommandTask(task string) bool {
	if containsAny(task, "command", "operator") || hasTaskWord(task, "cli") {
		return true
	}
	for _, invocation := range strings.Split(task, "forj ")[1:] {
		fields := strings.Fields(invocation)
		if len(fields) == 0 {
			continue
		}
		namespace, action, ok := strings.Cut(strings.Trim(fields[0], "`'\".,()"), ":")
		if !ok || namespace == "" || action == "" {
			continue
		}
		switch namespace {
		case "make", "atlas", "route", "migrate", "resources", "env", "build", "schedule":
			continue
		default:
			return true
		}
	}
	return false
}

// hasTaskWord bounds table cues so stable tenant rollouts retain their evaluator workflow.
func hasTaskWord(task string, words ...string) bool {
	for _, field := range strings.FieldsFunc(task, func(r rune) bool { return r < 'a' || r > 'z' }) {
		for _, word := range words {
			if field == word {
				return true
			}
		}
	}
	return false
}
