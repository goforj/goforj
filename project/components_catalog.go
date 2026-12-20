package project

// ComponentKey identifies a renderable project component.
type ComponentKey string

const (
	// ComponentFeature enables application-owned feature evaluation resources.
	ComponentFeature ComponentKey = "feature"
	// ComponentCLI enables generated CLI command support.
	ComponentCLI ComponentKey = "cli"
	// ComponentDemoApp enables the generated demo application surface.
	ComponentDemoApp ComponentKey = "demo_app"
	// ComponentNotification enables synchronous application notifications.
	ComponentNotification ComponentKey = "notification"
	// ComponentMail enables outbound mail wiring.
	ComponentMail ComponentKey = "mail"
	// ComponentAuth enables user, session, and auth route scaffolding.
	ComponentAuth ComponentKey = "auth"
	// ComponentAuthorization enables application-owned policies independently of identity.
	ComponentAuthorization ComponentKey = "authorization"
	// ComponentRBAC persists revisioned role assignments for this App.
	ComponentRBAC ComponentKey = "rbac"
	// ComponentOAuth enables OAuth provider scaffolding layered on auth.
	ComponentOAuth ComponentKey = "oauth"
	// ComponentWebAPI enables HTTP API runtime support.
	ComponentWebAPI ComponentKey = "web_api"
	// ComponentWebUI enables frontend runtime and static asset support.
	ComponentWebUI ComponentKey = "web_ui"
	// ComponentMetrics enables framework metrics.
	ComponentMetrics ComponentKey = "metrics"
	// ComponentObservability enables local metrics collection services.
	ComponentObservability ComponentKey = "observability"
	// ComponentGrafana enables generated dashboards on top of observability.
	ComponentGrafana ComponentKey = "grafana"
	// ComponentDocker enables generated docker-compose dependencies.
	ComponentDocker ComponentKey = "docker"
	// ComponentDatabaseMySQL enables MySQL database support.
	ComponentDatabaseMySQL ComponentKey = "database_mysql"
	// ComponentDatabasePostgres enables Postgres database support.
	ComponentDatabasePostgres ComponentKey = "database_postgres"
	// ComponentDatabaseSQLite enables SQLite database support.
	ComponentDatabaseSQLite ComponentKey = "database_sqlite"
	// ComponentScheduler enables scheduled task runtime support.
	ComponentScheduler ComponentKey = "scheduler"
	// ComponentCache enables application cache support.
	ComponentCache ComponentKey = "cache"
	// ComponentEvents enables application event publishing and subscription support.
	ComponentEvents ComponentKey = "events"
	// ComponentStorage enables application file and object storage support.
	ComponentStorage ComponentKey = "storage"
	// ComponentSearch enables application-owned lexical search indexes.
	ComponentSearch ComponentKey = "search"
	// ComponentJobs enables background job dispatch and processing support.
	ComponentJobs ComponentKey = "jobs"
)

// ComponentDefinition describes a project component, its wizard display, and its dependency contract.
type ComponentDefinition struct {
	Key             ComponentKey
	Label           string
	Description     string
	DefaultSelected bool
	Requires        []ComponentKey
	Parent          ComponentKey
	ExclusiveGroup  string
}

var componentCatalog = []ComponentDefinition{
	{Key: ComponentFeature, Label: "Feature Flags", Description: "Evaluate targeted rollouts with managed configuration snapshots", DefaultSelected: true},
	{Key: ComponentCLI, Label: "CLI", Description: "Add commands to run and manage your app", DefaultSelected: true},
	{Key: ComponentDocker, Label: "Docker", Description: "Run databases and tools locally", DefaultSelected: true},
	{Key: ComponentNotification, Label: "Notifications", Description: "Send synchronous messages through configured channels", DefaultSelected: true},
	{Key: ComponentMail, Label: "Mail", Description: "Send email from your app", DefaultSelected: true},
	{Key: ComponentAuth, Label: "Auth", Description: "User sign up, login, and sessions", DefaultSelected: true, Requires: []ComponentKey{ComponentMail, ComponentWebAPI, ComponentCache}},
	{Key: ComponentAuthorization, Label: "Authorization", Description: "Define permissions and enforce application policies"},
	{Key: ComponentRBAC, Label: "Persistent roles", Description: "Manage roles and membership in the database", Requires: []ComponentKey{ComponentAuthorization}, Parent: ComponentAuthorization},
	{Key: ComponentOAuth, Label: "OAuth", Description: "Sign in with external providers", DefaultSelected: true, Requires: []ComponentKey{ComponentAuth}, Parent: ComponentAuth},
	{Key: ComponentWebAPI, Label: "Web API", Description: "Build endpoints for clients and frontends", DefaultSelected: true},
	{Key: ComponentWebUI, Label: "Web UI", Description: "Serve a browser frontend", DefaultSelected: true},
	{Key: ComponentMetrics, Label: "Metrics", Description: "Track app health and request stats", DefaultSelected: true, Requires: []ComponentKey{ComponentWebAPI}},
	{Key: ComponentObservability, Label: "Observability", Description: "Collect local app metrics", DefaultSelected: true, Requires: []ComponentKey{ComponentDocker, ComponentMetrics}},
	{Key: ComponentGrafana, Label: "Grafana", Description: "View metrics dashboards", DefaultSelected: true, Requires: []ComponentKey{ComponentObservability}, Parent: ComponentObservability},
	{Key: ComponentDatabaseMySQL, Label: "Database (MySQL)", Description: "Store app data in MySQL", DefaultSelected: true, ExclusiveGroup: "database"},
	{Key: ComponentDatabasePostgres, Label: "Database (Postgres)", Description: "Store app data in Postgres", ExclusiveGroup: "database"},
	{Key: ComponentDatabaseSQLite, Label: "Database (SQLite)", Description: "Store app data in SQLite", ExclusiveGroup: "database"},
	{Key: ComponentScheduler, Label: "Scheduler", Description: "Run tasks on a schedule", DefaultSelected: true},
	{Key: ComponentCache, Label: "Cache", Description: "Cache temporary and computed values", DefaultSelected: true},
	{Key: ComponentEvents, Label: "Events", Description: "Publish and subscribe to application events", DefaultSelected: true},
	{Key: ComponentStorage, Label: "File Storage", Description: "Store private and public files or objects", DefaultSelected: true},
	{Key: ComponentSearch, Label: "Search", Description: "Query rebuildable lexical search indexes", DefaultSelected: true},
	{Key: ComponentJobs, Label: "Background Jobs", Description: "Send and process work outside requests", DefaultSelected: true},
}

// ComponentCatalog returns the canonical component definitions.
func ComponentCatalog() []ComponentDefinition {
	out := make([]ComponentDefinition, len(componentCatalog))
	copy(out, componentCatalog)
	return out
}

// ProjectWizardComponentDefinitions returns catalog entries shown in the project component wizard.
func ProjectWizardComponentDefinitions() []ComponentDefinition {
	return ComponentCatalog()
}

// ComponentDefinitionByKey returns the definition for a component key.
func ComponentDefinitionByKey(key ComponentKey) (ComponentDefinition, bool) {
	for _, definition := range componentCatalog {
		if definition.Key == key {
			return definition, true
		}
	}
	return ComponentDefinition{}, false
}

// ComponentDefinitionByLabel returns the definition for a wizard label.
func ComponentDefinitionByLabel(label string) (ComponentDefinition, bool) {
	for _, definition := range componentCatalog {
		if definition.Label == label {
			return definition, true
		}
	}
	return ComponentDefinition{}, false
}

// DefaultSelectedComponents returns the default component selection derived from the catalog.
func DefaultSelectedComponents() Components {
	var components Components
	for _, definition := range componentCatalog {
		if !definition.DefaultSelected {
			continue
		}
		components.SetEnabled(definition.Key, true)
	}
	return components.WithResolvedDependencies()
}
