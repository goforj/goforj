package workflows

// init separates a reversible schema edit from the longer model and repository workflow.
func init() {
	registerApplicationWorkflow(applicationWorkflowDefinition{
		id:        "goforj-add-migration",
		matches:   migrationOnly,
		docsTopic: migrationTopic,
		files:     []string{"migrations/<app>/<connection>/"},
		docs: []DocReference{
			{Path: "data/migrations.md", Heading: "Create a Migration"},
			{Path: "data/migrations.md", Heading: "Roll Back a Migration"},
		},
		commands: []string{"{forj} make:migration <name>", "{forj} migrate --dry-run", "{build}", "go test ./..."},
		steps: []PlanStep{
			{Action: "{forj} make:migration <name>", Purpose: "create the timestamped Go migration and register the selected App's stream"},
			{Action: "Read goforj-migrations and implement both directions with schema.Editor. Pair s.AddColumn with s.DropColumn, s.CreateTable with s.DropTable, and s.Index or s.UniqueIndex with s.DropIndex.", Purpose: "keep supported schema changes portable across database engines"},
			{Action: "{forj} migrate --dry-run", Purpose: "preview changes after confirming the development connection and App scope"},
			{Action: "{build}", Purpose: "compile the registered migration"},
			{Action: "Exercise Up and Down on an isolated database with the starting schema.", Purpose: "verify the forward change and restoration without rolling back unrelated work"},
		},
		warnings: []string{"Check go doc goforj.dev/schema.Editor before using s.SQL. Reserve it for unsupported operations and document why it is needed."},
	})
}

// migrationTopic recognizes column changes even when the request omits the word migration.
func migrationTopic(task string) bool {
	if hasTaskWord(task, "migration", "migrations") {
		return true
	}
	if hasTaskWord(task, "csv", "spreadsheet", "grid", "css", "layout", "frontend", "html", "ui", "markdown", "dashboard", "vue", "react") {
		return false
	}
	return hasTaskWord(task, "column", "columns", "table", "tables") || containsAny(task, "unique index", "database index", "index on ")
}

// migrationOnly leaves combined features with the workflows that also generate their adapters.
func migrationOnly(task string) bool {
	if !migrationTopic(task) || isDatabaseTransactionTask(task) || newHTTPMethod.MatchString(task) || appCommandTask(task) {
		return false
	}
	return !hasTaskWord(task, "model", "models", "repository", "repositories", "resource", "resources", "controller", "route", "endpoint", "job", "schedule", "event", "wire", "search")
}
