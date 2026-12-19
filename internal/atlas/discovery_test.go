// Package atlas_test exercises Project discovery as consumed by Atlas commands.
package atlas_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"goforj.dev/internal/atlas"
	"goforj.dev/internal/atlas/diagnostics"
	"goforj.dev/internal/atlas/workflows"
	"goforj.dev/version"
)

// TestProjectUsesGoForjConfig checks that the framework config supplies overrides for disk discovery.
func TestProjectUsesGoForjConfig(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".goforj.yml"), `
project_name: demo
module_name: example.com/demo
render:
  goforj_version: 0.18.0
  starter_kit: vue
  components:
    cli: true
    web_api: true
    web_ui: true
    jobs: true
    database_sqlite: true
`)
	writeFile(t, filepath.Join(root, ".env"), "QUEUE_DRIVER=nats\n")
	writeFile(t, filepath.Join(root, "cmd", "app", "main.go"), "package main\n")
	writeFile(t, filepath.Join(root, "app", "routes.go"), "package app\n")
	writeFile(t, filepath.Join(root, "cmd", "marketplace", "main.go"), "package main\n")
	writeFile(t, filepath.Join(root, "app", "marketplace", "routes.go"), "package marketplace\n")

	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/demo\nrequire goforj.dev v0.54.0\n")
	project := atlas.Project(root)
	if project.Name != "demo" {
		t.Fatalf("project name = %q", project.Name)
	}
	if project.GoForjVersion != "v0.54.0" || project.CLIVersion != version.Version {
		t.Fatalf("goforj version = %q", project.GoForjVersion)
	}
	if project.FrontendKit != "vue" {
		t.Fatalf("frontend kit = %q", project.FrontendKit)
	}
	if project.DatabaseDriver != "sqlite" {
		t.Fatalf("database driver = %q", project.DatabaseDriver)
	}
	if project.QueueDriver != "nats" {
		t.Fatalf("queue driver = %q", project.QueueDriver)
	}
	if !slices.Contains(project.Components, "web-api") || !slices.Contains(project.Components, "jobs") {
		t.Fatalf("components = %#v", project.Components)
	}
	if _, found := project.AppByName("marketplace"); !found {
		t.Fatalf("apps = %#v", project.Apps)
	}
}

// TestProjectUsesDerivedComponentEnvelopeWithoutWideningDefaultApp keeps project metadata complete while preserving App-local runtime and database choices.
func TestProjectUsesDerivedComponentEnvelopeWithoutWideningDefaultApp(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".goforj.yml"), `
project_name: multi-app
module_name: example.com/multi-app
render:
  components:
    cli: true
    database_sqlite: true
apps:
  worker:
    components:
      cli: true
      jobs: true
      database_postgres: true
`)
	writeFile(t, filepath.Join(root, "cmd", "app", "main.go"), "package main\n")
	writeFile(t, filepath.Join(root, "cmd", "worker", "main.go"), "package main\n")
	writeFile(t, filepath.Join(root, "app", "worker", "commands.go"), "package workerapp\n")
	writeFile(t, filepath.Join(root, ".env"), "QUEUE_DRIVER=redis\n")

	discovered := atlas.Project(root)
	if !slices.Contains(discovered.Components, "jobs") || !slices.Contains(discovered.Components, "database-postgres") {
		t.Fatalf("project component envelope = %#v", discovered.Components)
	}
	if discovered.DatabaseDriver != "sqlite" {
		t.Fatalf("default App database driver = %q, want sqlite", discovered.DatabaseDriver)
	}
	if discovered.QueueDriver != "" {
		t.Fatalf("default App queue driver = %q, want none for its disabled Jobs component", discovered.QueueDriver)
	}

	defaultApp := discovered.DefaultApp()
	workerApp, found := discovered.AppByName("worker")
	if !found {
		t.Fatal("missing worker App")
	}
	if slices.Contains(defaultApp.Runtimes, "jobs") || !slices.Contains(defaultApp.Runtimes, "cli") {
		t.Fatalf("default App runtimes = %#v, want only its CLI runtime", defaultApp.Runtimes)
	}
	if !slices.Contains(workerApp.Runtimes, "jobs") {
		t.Fatalf("worker App runtimes = %#v, want jobs", workerApp.Runtimes)
	}
}

// TestProjectIgnoresLegacyQueueDriver keeps deployment state environment-owned during Atlas discovery.
func TestProjectIgnoresLegacyQueueDriver(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".goforj.yml"), `
project_name: legacy
module_name: example.com/legacy
render:
  queue_driver: nats
  components:
    cli: true
    jobs: true
`)

	discovered := atlas.Project(root)
	if discovered.QueueDriver == "nats" {
		t.Fatal("Atlas treated legacy queue_driver YAML as active deployment state")
	}
}

// TestInventoryDiscoversSafeProjectResources checks the resource labels exposed to agents.
func TestInventoryDiscoversSafeProjectResources(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".goforj.yml"), `
project_name: demo
module_name: example.com/demo
render:
  starter_kit: vue
  components:
    cli: true
    web_api: true
    web_ui: true
    jobs: true
    events: true
    scheduler: true
    metrics: true
    database_sqlite: true
`)
	writeFile(t, filepath.Join(root, ".env"), `
APP_URL=http://localhost:9000
API_HTTP_PORT=9000
METRICS_API_PORT=19000
QUEUE_REPORTS_DRIVER=redis
QUEUE_REPORTS_NAME=reports
CACHE_SESSIONS_DRIVER=file
STORAGE_PUBLIC_DRIVER=local
EVENTS_AUDIT_DRIVER=null
LIGHTHOUSE_URL=ws://127.0.0.1:7777/lighthouse/ws/agent
`)
	writeFile(t, filepath.Join(root, "cmd", "app", "main.go"), "package main\n")
	writeFile(t, filepath.Join(root, "app", "routes.go"), `
package app

func ProvideRoutes() {
	_ = web.NewRouteGroup("/api/v1", nil)
}
`)
	writeFile(t, filepath.Join(root, "app", "commands.go"), "package app\n\ntype Commands struct {\n\tHealthCmd cmd.HealthCmd `cmd:\"\"`\n}\nfunc (r *Commands) CommandList() []command.Definition {\n return []command.Definition{\n  &r.ExportCmd,\n }\n}\n")
	writeFile(t, filepath.Join(root, "app", "schedules.go"), "package app\n\nfunc (r *ScheduleRegistry) Register() {\n\ts.Daily().Name(\"reports:daily\")\n}\n")

	inventory := atlas.Inventory(root)
	if !slices.Contains(inventory.Queues, "reports") || !slices.Contains(inventory.Caches, "sessions") ||
		!slices.Contains(inventory.Disks, "public") || !slices.Contains(inventory.EventBuses, "audit") {
		t.Fatalf("inventory resources = queues %#v caches %#v disks %#v events %#v", inventory.Queues, inventory.Caches, inventory.Disks, inventory.EventBuses)
	}
	if !slices.Contains(inventory.Routes["app"], "group /api/v1") {
		t.Fatalf("routes = %#v", inventory.Routes)
	}
	if !slices.Contains(inventory.Commands["app"], "HealthCmd") || !slices.Contains(inventory.Commands["app"], "ExportCmd") {
		t.Fatalf("commands = %#v", inventory.Commands)
	}
	if !slices.Contains(inventory.Schedules["app"], "reports:daily") {
		t.Fatalf("schedules = %#v", inventory.Schedules)
	}
	appResource, ok := resourceLinkByID(inventory.Resources, "app")
	if !ok || appResource.URL != "http://localhost:9000" || appResource.Source != "config" {
		t.Fatalf("app resource = %#v ok=%v resources=%#v", appResource, ok, inventory.Resources)
	}
	lighthouseResource, ok := resourceLinkByID(inventory.Resources, "lighthouse")
	if !ok || lighthouseResource.URL != "http://127.0.0.1:7777/lighthouse" ||
		lighthouseResource.Category != "operator" || lighthouseResource.Source != "env" || lighthouseResource.Runtime != "operator" {
		t.Fatalf("resources = %#v", inventory.Resources)
	}
}

// TestInventoryIgnoresStaleDisabledEventBuses verifies Atlas follows project capability selection instead of owner env residue.
func TestInventoryIgnoresStaleDisabledEventBuses(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".goforj.yml"), `
project_name: demo
module_name: example.com/demo
render:
  components: [cli]
`)
	writeFile(t, filepath.Join(root, ".env"), "CACHE_SESSIONS_DRIVER=redis\nEVENTS_AUDIT_DRIVER=redis\n")

	inventory := atlas.Inventory(root)
	if len(inventory.Caches) != 0 {
		t.Fatalf("stale Cache env resurrected Atlas caches: %#v", inventory.Caches)
	}
	if len(inventory.EventBuses) != 0 {
		t.Fatalf("stale Events env resurrected Atlas event buses: %#v", inventory.EventBuses)
	}
}

// TestInventoryUsesNamedAppEventsEnvelope verifies Atlas exposes shared buses when only a named App participates in Events.
func TestInventoryUsesNamedAppEventsEnvelope(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".goforj.yml"), `
project_name: demo
module_name: example.com/demo
render:
  components: [cli]
apps:
  events-worker:
    components: [cli, cache, events]
`)
	writeFile(t, filepath.Join(root, ".env"), "CACHE_REPORTS_DRIVER=memory\nEVENTS_AUDIT_DRIVER=inproc\n")

	inventory := atlas.Inventory(root)
	if !slices.Contains(inventory.Caches, "reports") {
		t.Fatalf("named Cache App did not expose Atlas caches: %#v", inventory.Caches)
	}
	if !slices.Contains(inventory.EventBuses, "audit") {
		t.Fatalf("named Events App did not expose Atlas event buses: %#v", inventory.EventBuses)
	}
}

// TestInventoryIgnoresStaleDisabledStorageDisks verifies Atlas follows project capability selection instead of owner env residue.
func TestInventoryIgnoresStaleDisabledStorageDisks(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".goforj.yml"), `
project_name: demo
module_name: example.com/demo
render:
  components: [cli]
`)
	writeFile(t, filepath.Join(root, ".env"), "STORAGE_PUBLIC_DRIVER=s3\n")

	inventory := atlas.Inventory(root)
	if len(inventory.Disks) != 0 {
		t.Fatalf("stale Storage env resurrected Atlas disks: %#v", inventory.Disks)
	}
	if _, ok := resourceLinkByID(inventory.Resources, "storage-public"); ok {
		t.Fatalf("stale Storage env resurrected an Atlas resource link: %#v", inventory.Resources)
	}
}

// TestInventoryUsesNamedAppStorageEnvelope verifies Atlas attributes shared Storage definitions to the participating App.
func TestInventoryUsesNamedAppStorageEnvelope(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".goforj.yml"), `
project_name: demo
module_name: example.com/demo
render:
  components: [cli]
apps:
  files:
    components: [cli, storage]
`)
	writeFile(t, filepath.Join(root, ".env"), "STORAGE_PUBLIC_DRIVER=local\n")

	inventory := atlas.Inventory(root)
	if !slices.Contains(inventory.Disks, "public") {
		t.Fatalf("named Storage App did not expose Atlas disks: %#v", inventory.Disks)
	}
	resource, ok := resourceLinkByID(inventory.Resources, "storage-files-public")
	if !ok {
		t.Fatalf("named Storage App did not expose Atlas resource links: %#v", inventory.Resources)
	}
	if resource.App != "files" {
		t.Fatalf("named Storage resource App = %q, want files", resource.App)
	}
}

// TestInventoryIgnoresStaleDisabledQueues verifies Atlas does not turn Queue env residue into Background Jobs capability.
func TestInventoryIgnoresStaleDisabledQueues(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".goforj.yml"), `
project_name: demo
module_name: example.com/demo
render:
  components: [cli]
`)
	writeFile(t, filepath.Join(root, ".env"), `
QUEUE_DRIVER=redis
QUEUE_REPORTS_DRIVER=redis
WORKER_QUEUE_EMAILS_DRIVER=redis
`)

	inventory := atlas.Inventory(root)
	if len(inventory.Queues) != 0 {
		t.Fatalf("stale Queue env resurrected Atlas queues: %#v", inventory.Queues)
	}
	for _, resource := range inventory.Resources {
		if resource.Category == "queue" {
			t.Fatalf("stale Queue env resurrected an Atlas resource link: %#v", inventory.Resources)
		}
	}
}

// TestInventoryKeepsNamedAppQueuesLocal verifies Atlas projects Queue resources only through participating Jobs Apps.
func TestInventoryKeepsNamedAppQueuesLocal(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".goforj.yml"), `
project_name: demo
module_name: example.com/demo
render:
  components: [cli]
apps:
  api:
    components: [cli, web_api]
  worker:
    components: [cli, jobs]
`)
	writeFile(t, filepath.Join(root, ".env"), `
QUEUE_DRIVER=workerpool
QUEUE_REPORTS_DRIVER=workerpool
API_QUEUE_EXPORTS_DRIVER=redis
WORKER_QUEUE_EMAILS_DRIVER=redis
`)

	inventory := atlas.Inventory(root)
	if len(inventory.Queues) != 3 {
		t.Fatalf("named Jobs App queues = %#v, want exactly default, emails, and reports", inventory.Queues)
	}
	for _, name := range []string{"default", "emails", "reports"} {
		if !slices.Contains(inventory.Queues, name) {
			t.Fatalf("named Jobs App queue %q missing from Atlas inventory: %#v", name, inventory.Queues)
		}
	}
	if slices.Contains(inventory.Queues, "exports") {
		t.Fatalf("disabled API App Queue overlay leaked into Atlas inventory: %#v", inventory.Queues)
	}
}

// TestDiagnosticsDiscoversSafeAtlasMetadata checks the connection, health, and metrics targets exposed to agents.
func TestDiagnosticsDiscoversSafeAtlasMetadata(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".goforj.yml"), `
project_name: demo
module_name: example.com/demo
render:
  components:
    cli: true
    web_api: true
    metrics: true
    database_postgres: true
`)
	writeFile(t, filepath.Join(root, ".env"), `
APP_URL=http://localhost:9100
DB_DRIVER=postgres # options: sqlite, mysql, postgres
DB_DATABASE=demo_app
METRICS_API_PORT=19100
`)
	writeFile(t, filepath.Join(root, "cmd", "app", "main.go"), "package main\n")
	writeFile(t, filepath.Join(root, "app", "routes.go"), "package app\n")

	provider := atlas.Diagnostics(root)
	connections, err := provider.DatabaseConnections(t.Context())
	if err != nil {
		t.Fatalf("database connections: %v", err)
	}
	if len(connections) != 1 || connections[0].Driver != "postgres" || connections[0].Database != "demo_app" {
		t.Fatalf("connections = %#v", connections)
	}
	url, err := provider.AbsoluteURL(t.Context(), diagnostics.URLRequest{App: "app", Path: "/health"})
	if err != nil {
		t.Fatalf("absolute url: %v", err)
	}
	if url != "http://localhost:9100/health" {
		t.Fatalf("url = %q", url)
	}
	metrics, err := provider.MetricsMetadata(t.Context(), diagnostics.MetricsMetadataRequest{App: "app", Runtime: "http"})
	if err != nil {
		t.Fatalf("metrics metadata: %v", err)
	}
	if len(metrics.Targets) != 1 || metrics.Targets[0] != "http://localhost:19100/metrics" {
		t.Fatalf("metrics = %#v", metrics)
	}
}

// writeFile creates a Project fixture with the same directory layout as a generated App.
func writeFile(t *testing.T, path string, content string) {
	t.Helper()
	dir := filepath.Dir(path)
	if dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", path, err)
		}
	}
	if err := os.WriteFile(path, []byte(strings.TrimLeft(content, "\n")), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// resourceLinkByID selects the registry entry whose ownership the test checks.
func resourceLinkByID(resources []workflows.ResourceLink, id string) (workflows.ResourceLink, bool) {
	for _, resource := range resources {
		if resource.ID == id {
			return resource, true
		}
	}
	return workflows.ResourceLink{}, false
}

// TestProjectTracksFrameworkUpgrades separates module upgrades from the original scaffold stamp.
func TestProjectTracksFrameworkUpgrades(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".goforj.yml"), "render:\n  goforj_version: 0.24.0\n")
	if got := atlas.Project(root).GoForjVersion; got != "" {
		t.Fatalf("missing module reported %q", got)
	}
	for _, tc := range []struct{ mod, want string }{
		{"module example.com/blog\nrequire goforj.dev v0.55.0", "v0.55.0"},
		{"module example.com/blog\nrequire (\n goforj.dev v0.56.0\n)", "v0.56.0"},
		{"require goforj.dev v0.55.0\nreplace goforj.dev => goforj.dev v0.56.1", "v0.56.1"},
		{"require goforj.dev v0.55.0\nreplace goforj.dev v0.55.0 => ../checkout", ""},
		{"require goforj.dev v0.55.0\nreplace goforj.dev v0.54.0 => ../checkout", "v0.55.0"},
		{"require goforj.dev/command v0.4.0", ""},
		{"require (", ""},
	} {
		writeFile(t, filepath.Join(root, "go.mod"), tc.mod+"\n")
		if got := atlas.Project(root).GoForjVersion; got != tc.want {
			t.Errorf("go.mod %q gave %q, want %q", tc.mod, got, tc.want)
		}
	}
}

// TestScheduleInventory follows the selected App's Wire providers across grouped schedules.
func TestScheduleInventory(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/desk\n")
	writeFile(t, filepath.Join(root, "cmd/app/main.go"), "package main\n")
	writeFile(t, filepath.Join(root, "cmd/worker/main.go"), "package main\n")
	writeFile(t, filepath.Join(root, "internal/desk/check_schedule.go"), `package desk
func (*CheckSchedule) Define(def *schedule.Definition) {
	def.EveryMinute().Name("desk:check")
	other.Name("unrelated")
	factory().Name("other")
	_ = func() { def.Name("nested") }
}
func (*OtherSchedule) Define(def *schedule.Definition) {
	def.Name("desk:other").EveryMinute()
}
func (*CleanupSchedule) Name() string { return "desk:cleanup" }
`)
	for app, handler := range map[string]string{"app": "CheckSchedule", "app/worker": "CleanupSchedule"} {
		arg := "task"
		if handler == "CheckSchedule" {
			arg = "registry.Defined(task)"
		}
		writeFile(t, filepath.Join(root, app, "wire/inject_schedules_app.go"), `package wire
import support "example.com/desk/internal/desk"
import registry "example.com/desk/internal/schedules"
func ProvideAppSchedules(task *support.`+handler+`, unused *support.OtherSchedule) *registry.AppSchedules {
	_ = registry.NewAppSchedules(registry.Defined(unused))
	return registry.NewAppSchedules(`+arg+`)
}
`)
	}
	got := atlas.Inventory(root).Schedules
	if !slices.Equal(got["app"], []string{"desk:check"}) || !slices.Equal(got["worker"], []string{"desk:cleanup"}) {
		t.Fatalf("unexpected App schedules %v", got)
	}
}
