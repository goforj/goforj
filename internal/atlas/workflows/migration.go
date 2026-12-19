package workflows

import (
	"strings"

	"goforj.dev/internal/atlas/skills"
)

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
			{Action: skills.MigrationPlan, Purpose: "choose migration boundaries and rollback order"},
			{Action: "{forj} make:migration <name>", Purpose: "create the timestamped Go migration and register the selected App's stream"},
			{Action: "Read goforj-migrations and implement both directions with schema.Editor. Pair s.AddColumn with s.DropColumn, s.CreateTable with s.DropTable, and s.Index or s.UniqueIndex with s.DropIndex.{migrationAdvice}", Purpose: "keep supported schema changes portable across database engines"},
			{Action: "{forj} migrate --dry-run", Purpose: "preview changes after confirming the development connection and App scope"},
			{Action: "{build}", Purpose: "compile the registered migration"},
			{Action: "Exercise Up and Down on an isolated database with the starting schema.", Purpose: "verify the forward change and restoration without rolling back unrelated work"},
		},
		warnings: []string{skills.DatabaseSelection, "Check go doc goforj.dev/schema.Editor before using s.SQL. Explain the missing DSL capability above each s.SQL call. Keep supported steps in the DSL."},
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
	return hasTaskWord(task, "column", "columns", "table", "tables") || containsAny(task, "unique index", "database index", "index on ", "foreign key", "check constraint",
		"composite index", "concurrent index", "index concurrently", "online index", "unique constraint", "validate constraint")
}

// migrationOnly leaves combined features with the workflows that also generate their adapters.
func migrationOnly(task string) bool {
	if !migrationTopic(task) || isDatabaseTransactionTask(task) || newHTTPMethod.MatchString(task) || appCommandTask(task) {
		return false
	}
	return !hasTaskWord(task, "model", "models", "repository", "repositories", "resource", "resources", "controller", "route", "endpoint", "job", "schedule", "event", "wire", "search")
}

// migrationAdvice identifies the relevant DSL operations for both standalone and composed schema plans.
func migrationAdvice(task string) string {
	hints := []string{skills.MigrationLayout}
	if containsAny(task, "foreign key", "belongs to", "relationship") || hasTaskWord(task, "reference", "references", "referencing", "cascade", "cascading") {
		hints = append(hints, "For a new child table use schema.ForeignID with References and, only for dependent rows, CascadeOnDelete. For existing tables use s.AddForeignKey and s.DropConstraint on PostgreSQL, MySQL or MariaDB. SQLite requires a rebuild.")
	}
	if containsAny(task, "unique", "index", "indices", "once per") {
		hints = append(hints, "Pass keys in order to s.Index or s.UniqueIndex. On an existing table use s.DropIndex before dropping indexed columns.")
	}
	if strings.Contains(task, "index") && containsAny(task, "concurrent", "online index") {
		hints = append(hints, "On PostgreSQL, chain Concurrently() on the index and its rollback. Each must be the only operation in its direction.")
	}
	if containsAny(task, "check constraint", "validate constraint", "not valid", "defer validation") {
		hints = append(hints, "Use s.AddCheck and s.DropConstraint on PostgreSQL, MySQL or MariaDB. SQLite requires a table migration. PostgreSQL supports NotValid() followed by s.ValidateConstraint in a later migration.")
	}
	if containsAny(task, "default value", "defaults to", "default to", "nullable", "backfill", "timestamp") {
		hints = append(hints, "Use Nullable() or a typed Default() for existing rows. AddColumn rejects CurrentTimestamp(), keys and references. Isolate any data backfill from the DSL steps.")
	}
	return " " + strings.Join(hints, " ")
}
