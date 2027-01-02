package skills

import (
	_ "embed"
	"sort"
	"strings"
)

// Skill describes one built-in Atlas guidance unit.
type Skill struct {
	Name        string
	Description string
	Content     string
}

// Prompt describes a workflow-oriented Copilot prompt.
type Prompt struct {
	Name        string
	Description string
	Content     string
}

// Catalog returns the built-in GoForj Atlas skills.
func Catalog() []Skill {
	catalog := []Skill{
		skill("goforj-catalog-search", "Choose lexical catalog search, typed filters, indexing visibility, and safe highlights.", catalogSearch),
		skill("goforj-authorization", "App-owned policies, scoped grants and permission checks.", authorization),
		skill("goforj-feature-rollouts", "Stable tenant rollouts, explicit fallback, and request configuration snapshots.", featureRollouts),
		skill("goforj-app-architecture", "Project, app, runtime, and package layout.", appArchitecture),
		skill("goforj-app-registration", "Inject dependencies through constructors and register service providers with Wire.", appRegistration),
		skill("goforj-make-commands", "Prefer GoForj make commands for framework scaffolding.", makeCommands),
		skill("goforj-go-package-design", "Package-scoped Go code and cohesive API shapes instead of class-style nesting.", goPackageDesign),
		skill("goforj-migrations", "Go schema DSL for migrations, columns, foreign keys, constraints, indexes, backfills and rollback.", migrations),
		skill("goforj-runtime-workflows", "Build, run, dev, app prefixes, and binaries.", runtimeWorkflows),
		skill("goforj-database-and-data-access", "Inject ORM sessions, generate models and compose typed queries and relationships.", databaseDataAccess),
		skill("goforj-orm", "Generate thin models, declare JSON, compression and encryption rules, inject orm.DB, and write typed queries, relationships, reports, SQL and transactions.", DatabaseSelection+"\n\n"+ModelPreparation+"\n\n"+DataAccessReview+"\n\n"+ormGuide),
		skill("goforj-observability", "Logs, metrics, app/runtime identity, and Lighthouse boundaries.", observability),
		skill("goforj-vue-starter-kit", "Build Vue screens with the existing shadcn-vue components, router, theme and authentication.", vueStarterKit),
		skill("goforj-react-starter-kit", "Build React screens with the existing shadcn/ui components, router, theme and authentication.", reactStarterKit),
		skill("goforj-templ-htmx-starter-kit", "templ and htmx starter kit paths, server-rendered UI, auth defaults, and embedded frontend assets.", templHTMXStarterKit),
		skill("goforj-testing-and-validation", "Validation commands and render hygiene.", testingValidation),
		skill("goforj-add-http-route", "Workflow for adding HTTP routes, controllers, services, and route verification.", addHTTPRoute),
		skill("goforj-add-app-command", "Workflow for adding app-owned CLI commands.", addAppCommand),
		skill("goforj-notification-delivery", "Choose synchronous notification senders and explicit fallback policies.", notificationDelivery),
		skill("goforj-add-job", "Workflow for adding durable queued jobs.", addJob),
		skill("goforj-add-schedule", "Workflow for adding recurring scheduler work.", addSchedule),
		skill("goforj-add-event-workflow", "Workflow for typed events and subscribers.", addEventWorkflow),
		skill("goforj-add-data-resource", "Workflow for repositories, migrations, cache, storage, and named data resources.", addDataResource),
		skill("goforj-wire-repair", "Workflow for diagnosing and fixing GoForj Wire errors.", wireRepair),
		skill("goforj-debug-runtime", "Workflow for runtime debugging with Atlas evidence.", debugRuntime),
		skill("goforj-multi-app-change", "Workflow for app selection and named app changes.", multiAppChange),
		skill("goforj-validate-change", "Workflow for selecting build, test, and inspection checks.", validateChange),
	}
	for _, guide := range FrameworkGuides() {
		catalog = append(catalog, guide.offlineSkill())
	}
	catalog = append(catalog, frontendSkills...)
	return append(catalog, componentSkills...)
}

// Prompts returns workflow-oriented Copilot prompt templates.
func Prompts() []Prompt {
	return []Prompt{
		prompt("goforj-create-app", "Create a named GoForj app.", "Use 'forj make:app <name>' and explain the generated 'app/<name>' and 'cmd/<name>' files."),
		prompt("goforj-add-route", "Add an HTTP route.", "Prefer 'forj <app> make:controller <name>' when the route belongs to a GoForj app."),
		prompt("goforj-add-job", "Add a queue job.", "Prefer 'forj <app> make:job <name>' and wire through the selected app's job Wire file."),
		prompt("goforj-add-schedule", "Add a schedule.", "Prefer 'forj <app> make:schedule <name>' and register in the selected app's 'schedules.go'."),
		prompt("goforj-review-package-design", "Review Go package structure.", "Look for unnecessary Java/PHP-style nesting and prefer cohesive package scope."),
		prompt("goforj-debug-runtime", "Debug runtime startup.", "Inspect app/runtime identity, logs, routes, schedules, and Atlas read-only tools before guessing."),
		prompt("goforj-review-change", "Review a GoForj change.", "Check app registration points, make-command usage, package scope, tests, and '/tmp' render hygiene."),
	}
}

// Names returns sorted built-in skill names.
func Names() []string {
	catalog := Catalog()
	names := make([]string, 0, len(catalog))
	for _, skill := range catalog {
		names = append(names, skill.Name)
	}
	sort.Strings(names)
	return names
}

// ByName returns a built-in skill by name.
func ByName(name string) (Skill, bool) {
	for _, skill := range Catalog() {
		if skill.Name == name {
			return skill, true
		}
	}
	return Skill{}, false
}

// skill normalizes embedded skill content so writers do not duplicate whitespace rules.
func skill(name string, description string, content string) Skill {
	return Skill{
		Name:        name,
		Description: description,
		Content:     strings.TrimSpace(content) + "\n",
	}
}

// prompt normalizes embedded prompt content for Copilot output.
func prompt(name string, description string, content string) Prompt {
	return Prompt{
		Name:        name,
		Description: description,
		Content:     strings.TrimSpace(content) + "\n",
	}
}

// Built-in skill content intentionally lives close to the catalog so required
// concepts and fixture assertions evolve together.
const appArchitecture = `
# GoForj App Architecture

Use the project/app/runtime model:

- 'cmd/app/main.go' is the default app binary entrypoint.
- 'app/' is the default app composition package.
- 'app/wire/' is default app Wire assembly.
- 'cmd/<name>/main.go' is a named app binary entrypoint.
- 'app/<name>/' is named app composition.
- 'internal/' contains shared implementation and domain packages.

Do not move business logic into 'app/'. The app layer composes and exposes behavior.
`

const appRegistration = `
# GoForj App Registration

Routes, commands, schedules, lifecycle hooks, and app-specific Wire registration belong to the selected app.

Common default app files:

- 'app/routes.go'
- 'app/commands.go'
- 'app/lifecycle.go'
- 'app/schedules.go'
- 'app/wire/inject_http_controllers_app.go'
- 'app/wire/inject_cmd_app.go'
- 'app/wire/inject_jobs_app.go'
- 'app/wire/inject_repositories_app.go'
- 'app/wire/inject_schedules_app.go'
- 'app/wire/inject_services_app.go'
- 'app/wire/inject_subscribers_app.go'

For named apps, use 'app/<name>/...' and 'app/<name>/wire/...'.

When a feature has multiple entry points, share behavior through an injected service. In internal/posts, store the injected orm.DB on Service.

    // NewService shares the configured database across publishing operations.
    func NewService(db orm.DB) *Service { return &Service{db: db} }
    // NewAddCmd gives editors access to the publishing service.
    func NewAddCmd(service *Service) *AddCmd { return &AddCmd{service: service} }
    // NewController gives HTTP requests access to the publishing service.
    func NewController(service *Service) *Controller { return &Controller{service: service} }

Add posts.NewService to appSet in inject_services_app.go. The command and controller makers register their own providers. Preserve those registrations. Do not call constructors in handlers or Run, store dependencies globally or add nil guards for required providers. Run 'forj build' and inspect wire_gen.go to confirm which instances Wire passes to the constructors.
`

const makeCommands = `
# GoForj Make Commands

Prefer GoForj make commands over raw file creation when a matching command exists.

Use unprefixed commands for the default app:

- 'forj make:controller users'
- 'forj make:job sync-users'
- 'forj make:schedule nightly-cleanup'
- 'forj make:command reports:export'
- 'forj make:migration create_invoices' for a new table
- 'forj make:model invoices --package invoices' after applying the migration

Use app-prefixed commands for named apps:

- 'forj <app> make:*'
- 'forj marketplace make:controller checkout'
- 'forj marketplace make:job sync-catalog'
- 'forj marketplace make:command billing:reports:sync'

The app prefix routes generated code into the selected app's registration and Wire files.

For typed commands, keep the public name and inputs in 'Define(cmd *command.Command)'. Use 'cmd.Name("reports:export").Summary("Export reports")'. Bind fields directly with 'cmd.Arg(&c.File)' or 'cmd.Flag(&c.DryRun)'. Keep service dependencies in the constructor. The maker updates 'Commands', 'NewCommands', 'CommandList' and the Wire provider set for the selected App. Check the command with '--help' and run it after 'forj build'.

Inspect existing source before running a maker. When help describes '--dry-run' as a removal preview, use it only with '--remove'. After changing a named queue in '.env', run 'forj generate' to refresh the accessors and environment contracts.
`

// GoChainLayout applies to fluent Go APIs regardless of the installed components.
const GoChainLayout = "Keep short method chains on one line when they describe one operation and fit within 100 columns, including indentation. For example, keep `cmd.Name(...).Summary(...)` together when it fits. Above 100 columns, wrap between calls. Keep string literals intact. When a chain combines distinct operations, put each stage on its own line even below that limit. Leave the dot at the end of the preceding line. Keep related arguments together. Apply this rule to queries, HTTP requests, validation rules and other builders."

// QueryLayout adds predicate formatting to the general rule for method chains.
const QueryLayout = GoChainLayout + " In a `Filter` with multiple predicates, put each predicate on its own line with a trailing comma. A direct lookup such as `db.Query[Ticket]().ByID(ctx, id)` fits on one line."

// structLayout keeps field mapping rules consistent in the Go skill and review plans.
const structLayout = "When a struct literal maps several fields or mixes copied values with defaults, put each field on its own line with a trailing comma. Keep simple literals like `Point{X: x, Y: y}` on one line."

// GoReadabilityReview covers layout decisions that gofmt leaves to the author.
const GoReadabilityReview = "Before finishing, review changed Go files for dense method chains, compound predicates and long composite literals. Group related inputs and split distinct steps across lines. " + structLayout + " Run gofmt after editing. It preserves long single-line expressions."

// GoDocComments keeps skills-only installations aligned with the Project instructions.
const GoDocComments = "Before finishing, check every new or changed Go declaration. Document each package, type, constant, package-level variable, function and method, including unexported ones. Start each doc comment with the declared name and write a complete sentence. Start package comments with `Package <name>`. Explain the purpose, constraints or decisions that callers and maintainers need. Avoid narrating ordinary control flow. Replace scaffold comments when behavior changes. Describe a concrete rule, such as `// List limits results to departments the caller can access.` Avoid comments that only repeat the method name."

const goPackageDesign = `
# GoForj Go Package Design

Before writing or reviewing Go, read the relevant sections of Google Go Style under .goforj/go-style/ from the Project root. Start with guide.md, use decisions.md for specific questions such as indentation confusion, and consult best-practices.md for examples.

` + QueryLayout + `

A command name and summary describe one command. This declaration fits on one line.

    cmd.Name("lantern:resolve").Summary("Resolve tickets waiting longer than seven days")

A longer summary takes the chain past 100 columns. Break after the dot.

    cmd.Name("lantern:resolve").
        Summary("Resolve tickets that have waited more than seven days for a customer response")

Use the injected mail manager to select the default mailer. Keep the recipient's email and name together in one call.

    mailer := manager.Default()
    return mailer.Message().
        To(email, name).
        Subject(subject).
        Text(body).
        Send(ctx)

` + structLayout + `

    p := Person{
        ID:          u.ID,
        Username:    u.Username,
        Name:        u.DisplayName,
        Role:        "customer",
        Departments: []int64{},
    }

` + GoDocComments + `

Keep Go packages as flat, self-contained, and portable as practical. Begin with one cohesive package for a responsibility and add files inside it as the implementation grows.

Create a subpackage only when the extracted responsibility has a cohesive API and can stand on its own. A useful boundary should be understandable and testable independently, have a clear owner, remain useful without knowledge of its parent directory, and simplify dependencies rather than merely rearranging files.

Good package-scoped code:

- 'internal/billing/service.go'
- 'internal/billing/repository.go'
- 'internal/billing/controller.go'
- 'internal/billing/jobs.go'
- 'internal/billing/schedules.go'

Avoid unnecessary nesting such as:

- 'internal/billing/services/reporting/sync/service.go'
- 'internal/billing/controllers/http/v1/admin/controller.go'

Avoid Java/PHP-style category nesting such as 'services', 'handlers', 'models', 'types', or 'utils' merely to sort code. File count, type count, and directory symmetry do not justify a package boundary.

Grouped make-command names can express command namespace, for example 'forj make:command billing:reports:sync'. Use a group only when that area is a real package responsibility, not as an organizational label for one implementation.

Package-scoped implementation still registers through the selected app's composition files.

When several returned values describe one application result, prefer a named result struct with meaningful fields over an expanding tuple. Preserve conventional and naturally small returns such as '(value, error)'; do not introduce a struct merely to satisfy a numeric rule.
`

// MigrationPlan puts dependency decisions before file generation in both Atlas workflows.
const MigrationPlan = "Create one migration per new table by default. Before generating migrations, map foreign keys from child tables to their parents. " +
	"Create parents before children in Up and drop children before parents in Down. A foreign key alone does not justify a shared migration. " +
	"Group tables only when they must be applied and rolled back as a unit. Explain why in the migration type's doc comment."

// MigrationLayout keeps schema examples consistent across local guidance and MCP plans.
const MigrationLayout = "For separate migrations, check that the parent filename sorts before the child filename. Migrations created in the same second sort by name. " +
	"Put each column on its own line in s.CreateTable. Write schema constructors directly so names, types and constraints stay visible. Avoid local shorthand like id(), dept() or stamp(). End each column with a comma and close the call on its own line. Keep indexes with their table. In a shared migration, leave a blank line between tables."

// DatabaseSelection keeps local test setup separate from the App's database configuration.
const DatabaseSelection = "Keep the App's configured database unless the user requests a change. Check .goforj.yml and the active App environment. Use the existing Docker Compose service for local development when available. If the service is unavailable, report which checks are blocked. Do not switch the App to SQLite to unblock tests. Run tests against an isolated database without changing DB_DRIVER, DB_SUPPORTED_DRIVERS or DB_DATABASE in .env, .env.example or .env.testing."

// SchemaAPI matches the documentation lookup to the editor type in the generated migration.
const SchemaAPI = "Keep the generated schema import. Run 'go doc goforj.dev/database/schema.Editor' for the database module or 'go doc goforj.dev/schema.Editor' for the framework package."

const migrations = `
# GoForj Migrations

` + DatabaseSelection + `

Use 'forj make:migration <name>' to create a timestamped Go file under 'migrations/<app>/<connection>/'. The default App and connection use 'migrations/app/default/'.

` + SchemaAPI + ` Check Column in the same package. Implement Up and Down with schema.Editor. Use the DSL for every operation it can express, even when another step needs SQL.

## Create related tables in separate migrations

` + MigrationPlan + " " + MigrationLayout + `

Run 'forj make:migration create_teams' and 'forj make:migration create_members'. The members table references teams, so check the generated filenames. If the timestamps match, create_members sorts before create_teams. Give the new child migration a later timestamp in its filename before applying either migration. Never rename an applied migration. Confirm the order with 'forj migrate --dry-run'.

### 2026_01_01_000001_create_teams.go

    // Up
    s.CreateTable("teams",
        schema.ID("id"),
        schema.String("name", 80),
    )

    // Down
    s.DropTable("teams")

### 2026_01_01_000002_create_members.go

Reference teams.id and keep both indexes with members. Each handle must be unique within its team.

    // Up
    s.CreateTable("members",
        schema.ID("id"),
        schema.ForeignID("team_id").References("teams", "id").CascadeOnDelete(),
        schema.String("handle", 80),
        schema.Text("bio").Nullable(),
        schema.Boolean("active").Default(true),
        schema.Timestamp("created_at").CurrentTimestamp(),
    )
    s.UniqueIndex("members", "members_team_handle", "team_id", "handle")
    s.Index("members", "members_created", "created_at")

    // Down
    s.DropTable("members")

If two tables reference each other, grouping them alone cannot resolve the cycle. On PostgreSQL, MySQL and MariaDB, add one foreign key after both tables exist and drop that constraint first in Down. On SQLite, declare both references when creating the tables and test both directions with foreign keys enabled.

Dropping a table removes its indexes too. Use CascadeOnDelete only when deleting the parent should delete its children. ForeignID alone sets the column type. References enforces the relationship.

## Choose columns and defaults

Columns are required unless you call Nullable(). Use schema.ID for an auto-generated primary key or PrimaryKey() on one application-supplied key. Use Unique() for a single column on a new table. For a combination of columns, use s.UniqueIndex in key order. A unique index does not create a composite primary key.

Use schema.Integer or schema.BigInteger for signed numbers, schema.Boolean for flags, schema.String for bounded strings and schema.Text for long text. On PostgreSQL schema.Timestamp represents an instant and schema.DateTime stores a local date and time without a time zone. CurrentTimestamp() evaluates the insert time. Default() accepts a compatible literal string, signed integer or boolean. A string containing a SQL expression is still a literal.

## Change an existing table

    // Up
    s.AddColumn("posts", schema.Text("visibility").Default("private"))
    s.Index("posts", "posts_visibility", "visibility")
    // Down
    s.DropIndex("posts", "posts_visibility")
    s.DropColumn("posts", "visibility")

Pair Index or UniqueIndex with DropIndex on an existing table. AddColumn rejects primary keys, Unique(), References() and CurrentTimestamp(). Add a plain column first and use a separate unique index or named constraint where supported. Check existing rows before enforcing uniqueness. Use a table migration for changes the engine cannot apply in place.

## Choose constraints by engine

PostgreSQL, MySQL and MariaDB support named constraints on existing tables. Pass a trusted predicate to AddCheck and pair foreign key columns in the same order.

    // Up
    s.AddForeignKey("orders", "orders_team_fk", []string{"team_id"}, "teams", []string{"id"})
    s.AddCheck("orders", "orders_total_check", "total >= 0")
    // Down
    s.DropConstraint("orders", "orders_total_check")
    s.DropConstraint("orders", "orders_team_fk")

SQLite needs a table rebuild to change these constraints. Prefer References() at creation. The DSL has no inline CHECK constructor. Preserve existing rows, indexes and triggers when a rebuild is necessary.

On PostgreSQL, chain NotValid() on AddCheck or AddForeignKey to defer checking historical rows. Repair violations before calling s.ValidateConstraint("orders", "orders_total_check") in a later migration. For an online index, use s.Index("orders", "orders_created", "created_at").Concurrently() and s.DropIndex("orders", "orders_created").Concurrently() as the only operations in their respective directions. UniqueIndex also supports Concurrently(). Keep concurrent indexes out of explicit transactions.

Use s.Dialect() for engine-specific steps. MariaDB shares "mysql". Implement schema.DialectMigration with AppliesTo when the entire migration belongs only in one engine's history. Use s.Noop() alone for an intentionally empty direction.

## Limit raw SQL

Reserve s.SQL for an unsupported operation such as a data backfill or a partial index. Above each call, explain what the pinned API cannot express and which engines support the statement. Keep schema changes in the DSL. Pass one complete statement per call. Leave transaction control to the runner. For a backfill, state how rollback protects pre-existing data. Never invent a destructive inverse.

Check both directions with schema.Statements(driver, direction) or schema.Compile(driver, direction) and exercise the migration on a disposable database with representative rows. Rendering alone cannot prove that existing rows survive or constraints work.

Confirm the local database and preview 'forj migrate --dry-run'. In multi-App Projects, unqualified migrate covers all streams. Scope the preview and apply to the intended App and connection, for example 'forj admin migrate --connection archive --dry-run'. Keep the generated init registration in the migration file. Use 'forj render' to refresh the generated stream and catalog when adding a migration by hand. Apply the migration with 'forj migrate' before deriving models from the database.
`

const runtimeWorkflows = `
# GoForj Runtime Workflows

Default app commands:

- 'forj build'
- 'forj run'
- 'forj dev'
- 'forj route:list'
- 'forj migrate'

Named app commands:

- 'forj marketplace build'
- 'forj marketplace run'
- 'forj marketplace route:list'
- 'forj marketplace scheduler'

Built binaries map to app entrypoints:

- './bin/app'
- './bin/<app>'
`

// ormGuide ships the native workflow even before a Project enables a database.
//
//go:embed orm.md
var ormGuide string

// ModelPreparation establishes the shared API before anyone implements database access.
const ModelPreparation = "Before writing or delegating persistence code, map each application table to its existing or planned model. After applying migrations, generate missing models together in the owning package. Inspect queries_gen.go for typed columns, relationships and query methods. Share those APIs and the orm.DB transaction boundary with anyone implementing the feature."

// DataAccessReview gives implementation and validation the same criteria for SQL exceptions.
const DataAccessReview = "Review each changed database operation against the pinned ORM. Use generated queries for reads and writes, relationships for related rows and typed reports for aggregates. For unsupported shapes, prefer named SQL or RawAs when available. Reserve direct database/sql calls for a specific capability the ORM lacks. Explain that limitation beside the call and test its access scope and transaction behavior. Check for unused generated models and duplicate *sql.DB injection."

// NativeModels keeps the model ownership and transaction rules consistent across Atlas surfaces.
const NativeModels = ModelPreparation + " Read goforj-orm for models, field storage, transactions, reports and custom SQL. Run 'forj make:model posts --package posts' against the applied table on the default database. Keep Post and reusable PostQuery methods in internal/posts/post.go. Generate related models in the same package so ormgen can infer relationship fields from foreign keys. Let ormgen own queries_gen.go and the marked relationship blocks. Maintain scalar fields in the Go model before regenerating. Inject orm.DB from database.NewORM once into the service. Call db.Query[posts.Post]().All(ctx) or compose typed filters with posts.Posts(). Pass the callback session tx to every helper in db.Transaction(ctx, func(tx orm.DB) error { ... }). Skip per-model repository providers. " + DataAccessReview

const databaseDataAccess = `
# GoForj Database And Data Access

` + DatabaseSelection + `

` + NativeModels + `

` + QueryLayout + `

Agents should inspect schema through Atlas read-only tools when available. Do not guess table names when the project can report them.

Use connections.Connection(name) for a named session. Resolve it before opening a transaction.

Check the installed Crypt major version before editing encrypted fields. With 'goforj.dev/crypt/v2', use 'crypt.Encrypt(value)' and 'crypt.Decrypt[T](token)'. Read model text as 'string' and compressed data as '[]byte'. Keep the existing APP_KEY and previous keys during upgrades.

Keep reusable filters on the model query type. Controllers, commands, jobs and frontend code should call application services.

Never expose database secrets in agent output. Read-only query tools must be bounded by timeout and row limits.
`

const observability = `
# GoForj Observability

Use app/runtime identity when reasoning about logs and metrics:

- 'app'
- 'runtime'
- 'instance'

Each App wires its routes, resource managers, logger, and inspect history into the shared Lighthouse runtime. Look in the App's wiring for missing resources or inspects. Group metrics by App. Lighthouse is the operator UI; Atlas is the agent-facing guidance and read-only tool layer.
`

// vueDesign preserves starter defaults for clients with guidelines alone.
var vueDesign = frontendWorkflow("goforj-shadcn-vue") +
	" Inspect the Vue starter's components.json and src/components/ui for shadcn-vue controls. " +
	"For sidebar navigation extend AppSidebar.vue and NavMain.vue with SidebarMenuButton. Preserve collapse, keyboard and mobile behavior. " +
	"Give each screen and record a Vue Router deep link."

// reactDesign points to the installed React shell and link components.
var reactDesign = frontendWorkflow("goforj-shadcn-react") +
	" Inspect the React starter's components.json and src/components/ui for shadcn/ui controls. " +
	"Extend AppSidebar in src/App.tsx with SidebarMenuButton and React Router links. Keep collapse and mobile behavior. Give each destination a real URL."

// templDesign keeps direct page requests and partial swaps consistent.
var templDesign = frontendWorkflow("goforj-templ-components") +
	" Extend the existing templ/htmx pages, shared layout and navigation in the owning App. " +
	"Find layout.templ in the starterui package. Reuse Basecoat styles and appSidebarNavigation. Verify direct URLs, htmx swaps and full-page history restoration."

// componentReuse keeps feature styling compatible with the installed design system.
const componentReuse = "Read src/style.css and a working screen before editing. Use the local Button, Input, Dialog and other available controls. Compose missing features from those controls and existing theme tokens. A disabled showcase can still leave the components installed. Check the files before assuming anything is missing. Keep custom styles local to the feature. Verify the result in the existing layout and test keyboard navigation, theme switching and sign-in where enabled."

// vueStarterKit connects the local design and review skills to the installed App.
var vueStarterKit = vueDesign + "\n\n" + vueApplication + `

Read src/main.ts, src/App.vue and src/router.ts. Add screens under src/views and extend the existing routes and navigation. Check src/components/AppSidebar.vue and src/components/PageHeader.vue before creating equivalents. Keep the router, theme initialization and stylesheet imports in src/main.ts unless the task requires changing them.

` + componentReuse + `

Default app frontend source lives under:

- 'cmd/app/frontend/'

Named app frontend source lives under:

- 'cmd/<app>/frontend/'

Frontend Auth follows Go Auth by default. With '--frontend-auth=off', the dashboard is public even when the API requires authentication. With '--frontend-auth=on', the CLI enables Go Auth and its dependencies. Use the generated user creation command for real users.

Load feature-local server data in the owning view/component or a colocated composable. Do not promote feature-local server state into a global store merely to share loading machinery.

Keep fast requests visually stable: delay transient skeletons or spinners briefly so a response that resolves immediately does not flash a loading state. During refresh or revalidation, retain usable content until replacement data is ready. Render deliberate loading, error, empty, and ready states without adding an artificial delay after data has arrived.
`

// reactStarterKit combines the shared workflow with React entry points.
var reactStarterKit = reactDesign + `

Read src/main.tsx and src/App.tsx. Extend the existing routes and navigation. Keep the router, theme initialization and stylesheet imports in src/main.tsx unless the task requires changing them.

` + componentReuse + `

Default app frontend source lives under:

- 'cmd/app/frontend/'

Named app frontend source lives under:

- 'cmd/<app>/frontend/'

Check the App's local configuration for ports. When available, use Atlas 'resource-inventory' and 'get-absolute-url'. Keep generated frontend assets in the owning app's command tree, not under shared backend packages.

Frontend Auth follows Go Auth by default. With '--frontend-auth=off', the dashboard is public even when the API requires authentication. With '--frontend-auth=on', the CLI enables Go Auth and its dependencies. Use the generated user creation command for real users.

Load feature-local server data in the owning route/component or a colocated hook. Do not promote feature-local server state into global context merely to share loading machinery.

Keep fast requests visually stable: delay transient skeletons or spinners briefly so a response that resolves immediately does not flash a loading state. During refresh or revalidation, retain usable content until replacement data is ready. Render deliberate loading, error, empty, and ready states without adding an artificial delay after data has arrived.
`

// templHTMXStarterKit combines the shared workflow with server-rendered entry points.
var templHTMXStarterKit = templDesign + `

For the templ/htmx starter, start in 'internal/starterui/controller.go' for routes and 'internal/starterui/dashboard.templ' for the first page. Keep shared navigation in 'layout.templ'. Edit the .templ sources and let 'forj dev' or 'forj build' regenerate *_templ.go. Run 'go test ./internal/starterui' after a build.

For a named App, follow the starterui import in its routes.go to find its own templates.

With the component library enabled, the blog search example reuses postList for the initial page and the htmx response. Keep both paths inside renderAppPage so they share the same session checks. Use 'r.IsHTMXTarget("post-list")' when the installed web.Context supports it. It excludes history restoration so Back gets a full page. Use 'r.IsHTMX()' and 'r.HTMXRedirect(path)' for full browser redirects after login or logout. Look for the shell styles in 'src/shell.css' or in 'layout.templ' on older starters.

Default app frontend source lives under:

- 'cmd/app/frontend/'

Named app frontend source lives under:

- 'cmd/<app>/frontend/'

Check the owning App's routes.go before changing UI routes. When available, use Atlas 'workflow-plan', 'resource-inventory' and 'get-absolute-url'. Keep server-rendered page behavior close to the owning UI package and avoid moving app composition into shared runtime code.

Frontend Auth follows Go Auth by default. With '--frontend-auth=off', the dashboard is public even when the API requires authentication. With '--frontend-auth=on', the CLI enables Go Auth and its dependencies. Use the generated user creation command for real users.

Resolve data required for the initial page contract before rendering that page. For htmx refreshes, keep existing content in place while the request is pending and delay transient progress indicators so fast responses do not visibly flash. Use a stable target and intentional error or empty state instead of clearing the region before replacement content arrives.
`

const testingValidation = `
# GoForj Testing And Validation

` + GoReadabilityReview + `

` + DataAccessReview + `

` + HTTPValidationReview + `

` + DatabaseSelection + `

Test each behavior at the smallest boundary that exercises it. Call pure functions directly. For service tests that need persistence, look for 'internal/testing/<app-name>/testdb' and use 'db := testdb.New(t)' for a fresh migrated SQLite database. Use 'testdb.Connections(t)' when the service needs named connections. Neither starts the HTTP App.

Keep repeated setup in small test helpers with 't.Helper()'. Name actors by role and use the IDs returned by inserts. If the installed ORM includes ormtest, import it from the same package tree as orm.DB ('goforj.dev/database/orm/ormtest' or 'goforj.dev/orm/ormtest'). Use 'ormtest.Insert(t, db, row)' for fixtures and 'ormtest.RequireCount(t, query, want)' for persisted results. Keep the operation under test and its expected outcome visible. For rejection cases, vary one input at a time, check the specific error and verify affected records stayed unchanged when that matters.

For HTTP integration tests, check for 'internal/testing/<app-name>/app_generated.go'. When present, use its in-process client to exercise the selected App's routes. Create a fresh instance with 'a := app.New(t)' and inspect its enabled managers through 'a.Resources'. Cache stores are isolated in memory for each test App. The generated HTTP test helper creates temporary SQLite databases. SQLite support is built in, so the helper needs no changes to DB_SUPPORTED_DRIVERS. Test engine-specific behavior on an isolated instance of the configured engine. Use the configured resource name (usually 'default') to inspect a.Mail, a.Events, a.Notifications, or a.Queues when enabled. When the generated App exposes 'a.DB', use it to inspect writes made by HTTP handlers. A separate 'testdb.New(t)' creates an unrelated database.

When available, 'customer := a.Users.Create()' creates an active, verified account and returns its model and signed-in client. Use 'customer.ID' for related rows and 'customer.Get(path)' for requests. Each call uses a separate session. The test App owns its signing key. Keep registration and login tests explicit. Use 'a.ActingAs(login, password)' for an existing account. Registration can sign in its caller, so use a separate client for registration when the original client should stay anonymous.

For web.BindValid responses, use 'RequireValidationError("email")' when supported to check HTTP 422 and the specific field. Use 'RequireJSONPath' for a particular code or a custom error shape and 'RequireJSON' for typed responses. Start with valid input and change the field under test.

In generated Apps that wire appSubscriberSet into testHTTPSet, 'app.New(t)' registers the App's subscribers on isolated synchronous buses. 'a.Events["default"].Records()' includes failed publish attempts. Assert the subscriber's effect separately. For a queued handoff, check the payload before running the job.

When a transaction must roll back on queue rejection, use 'a.Jobs.FailNext(err)' and check the stored row, an unrelated row and any success effects. A database rollback cannot undo an accepted job. Use a transactional outbox when both writes must succeed together.

For jobs dispatched through the generated manager or its queue handles, use 'a.Jobs.AssertDispatchedOn(t, "billing", "invoice")' to check routing. Compare 'a.Jobs.RequirePayload(t, invoice)' with the persisted record when exactly one job matches the typed definition. For several jobs, inspect 'a.Jobs.Records()'. Check denied requests with 'a.Jobs.AssertNothingDispatched(t)' on a fresh App. Use 'a.Jobs.FailNext(err)' to test a rejected enqueue.

The isolated App loads the handlers from 'inject_jobs_app.go' without starting workers. Use the App's own bindings so a missing registration fails the test. Check the error from 'a.Jobs.Run(ctx, 0)' and assert the handler's effect. Each call runs one attempt without middleware or automatic retries. To test recovery, clear the failure and run the same record again.

Check effects on the App that handled the request. When generated, use 'a.Outbox().RequireCount(1).RequireSentTo(email)' for accepted mail to a direct recipient, 'a.Notifier().RequireRecorded(message)' for a notification attempt, and 'a.Disk().RequireContent(path, want)' for exact file bytes. Select a named resource with 'a.Disk("public")', 'a.Outbox("billing")' or 'a.Notifier("alerts")'. When several messages were sent, use 'a.Mail["default"].RequireMessage(t, matches)' to check the recipient and subject on the same message. Check for unexpected effects after rejected requests as well.

For failure tests, 'a.Mail["default"].SetError(err)' prevents mail capture until you call 'SetError(nil)'. Notifications record valid attempts even when sending fails. Use 'a.Notifications["default"].RespondNext(err)' for a single failure or 'Respond(err)' for a persistent failure. Check the returned error and use 'Attempts()' to verify retry order. Neither recorder proves external delivery.

For generated Apps with Feature and SetFlags, use 'a.SetFlags(map[string]feature.Flag{"sale": feature.Default(true)})' to replace the default evaluator's flags. A second argument selects a named evaluator. Scheduled rules use the App clock.

When a service owns a deadline, inject the generated internal/runtime.Clock and call its Now method. If the installed framework includes goforj.dev/testing/testclock, create 'clock := testclock.New(start)' at a fixed instant. Pass it directly to the service or use 'app.NewWithClock(t, clock)' for HTTP tests. Use 'clock.Advance(time.Second)' to check behavior before, at and after the deadline. Invoke the worker or schedule explicitly after advancing. With the generated clock-aware Users helper, 'a.Users.Create()' timestamps the account at the current App time. Advancing the clock leaves session expiration, system timers and request deadlines on wall time.

If rendering would remove a helper used by existing tests, restore the previous App configuration or migrate those tests before retrying. Preserve the tests and their assertions. Use 'goforj.dev/web/webtest' for an isolated handler or middleware test.

When validating GoForj framework renders, render test projects in '/tmp'. Never render test projects inside the GoForj repo.

Prefer focused tests first, then rendered smoke tests when templates or generated behavior changed.
`

// HTTPHandlerDesign keeps the same route boundary in Project instructions, skills and workflow plans.
const HTTPHandlerDesign = "Each handler should bind its own input, call a typed service method and return the response. Share authentication and error handling where useful. Avoid forwarding operation names to a shared switch."

// HTTPValidation keeps writable fields explicit for both request structs and generated models.
const HTTPValidation = "For JSON requests, use the same rules for custom request structs and generated models. On create and update, define writable fields with `input.Define` and bind with `web.BindValid(ctx, spec)` before calling the service. Keep business rules, permissions and database checks in the service."

// HTTPValidationReview flags duplicated field checks while preserving existing endpoint contracts.
const HTTPValidationReview = "Review changed JSON handlers for handwritten binding and field checks. Prefer input.Define and web.BindValid when the pinned versions support the request. Explain any custom binding, such as rejecting unknown fields or handling nested uploads. Preserve body limits, accepted media types and existing error responses."

const addHTTPRoute = `
# GoForj Add HTTP Route

Use this skill when adding or changing HTTP routes, controllers, request handling, or JSON responses.

Inspect the owning App's routes.go and wire/inject_http_controllers_app.go. If Atlas MCP is available, also check these tools:

- 'application-info'
- 'project-layout'
- 'workflow-plan' with the task
- 'registration-points' for the selected app

Prefer the make-command path:

- default app: 'forj make:controller <name>'
- named app: 'forj <app> make:controller <name>'

` + HTTPHandlerDesign + ` Put business behavior in an application service under 'internal/<domain>'. Wire service constructors through the selected app's service set. Do not edit 'wire_gen.go'.

Check the pinned APIs in 'goforj.dev/validation/input' and 'goforj.dev/web'. ` + HTTPValidation + `

For example, only the subject is writable when renaming a ticket. Pass the ticket ID from the route and the caller from the authenticated session to the service.

    // renameTicket selects the fields a caller can change.
    type renameTicket struct {
        Subject string ` + "`json:\"subject\"`" + `
    }

    // renameRules requires a nonblank subject.
    var renameRules = input.Define(func(p *renameTicket, r *input.Rules) {
        r.Field(&p.Subject).NotBlank().MaxLen(180)
    })

Bind the request in the handler before calling the service.

    payload, err := web.BindValid(ctx, renameRules)
    if err != nil {
        return err
    }

Set server-owned values after binding. Use JSON tags for the client's field names. MaxLen counts Unicode code points. Keep a separate byte check when the API limits bytes.

The input decoder ignores unknown keys and rejects explicit null for selected fields. For PATCH, use optional pointer fields to distinguish omission from zero or false. If null clears a value, use a decoder that preserves all three states. Test each case.

` + HTTPValidationReview + `

Run the selected App's build after changing its HTTP contract. Check the operation in its generated OpenAPI document at 'build/openapi.json' for the default App or 'build/<app>/openapi.json' for a named App. The App embeds that document in its executable.

For images or other cacheable file responses, choose an explicit browser cache policy. Use an 'ETag' or 'Last-Modified' validator when content can be revalidated, honor conditional requests with '304 Not Modified', and keep storage lookup and authorization in the application boundary rather than coupling controllers to a filesystem or cloud SDK.

Verify with:

- 'forj build'
- 'go test ./...'
- 'forj route:list' or 'forj <app> route:list'. When command help lists '--json', use it to inspect route entries programmatically.
- Atlas 'route-list' when available
`

const addAppCommand = `
# GoForj Add App Command

Use this skill when adding operator-facing CLI behavior to a generated App.

Inspect the owning App's commands.go and wire/inject_cmd_app.go. If Atlas MCP is available, also check these tools:

- 'application-info'
- 'project-layout'
- 'workflow-plan'
- 'registration-points'

Prefer:

- default app: 'forj make:command <name>'
- named app: 'forj <app> make:command <name>'

For example, run 'forj make:command posts:add'. Keep the generated registration and adapt internal/posts/add_cmd.go. With an injected service and a Title string field, bind the argument before execution:

    // Define binds the title before the command runs.
    func (c *AddCmd) Define(cmd *command.Command) {
        cmd.Name("posts:add").Summary("Publish a post")
        cmd.Arg(&c.Title).Help("Post title")
    }

    // Run propagates cancellation to the service.
    func (c *AddCmd) Run(ctx context.Context) error {
        return c.service.Add(ctx, c.Title)
    }

Use cmd.Flag(&c.DryRun) for a corresponding boolean option. Keep the constructor NewAddCmd(service *Service) and register NewService in inject_services_app.go. Run 'forj build', inspect 'forj posts:add --help', then run 'forj posts:add "First post"' on a development database. Use 'forj run <command>' to force App dispatch when a native command has the same name.

Commands should parse input, call application services, and report output. They should not create repositories, managers, clients, or services directly. Register through the selected app's 'commands.go' and 'inject_cmd_app.go' surfaces.

Verify with 'forj build', Go tests, and a test invocation. Atlas 'command-list' can also confirm registration when available.
`

const addJob = `
# GoForj Add Job

Use this skill when work needs durable background execution, retries, worker lifecycle, or a stable operational job name.

Inspect the owning App's wire/inject_jobs_app.go. If Atlas MCP is available, also check these tools:

- 'application-info'
- 'workflow-plan'
- 'registration-points'
- 'scenario-guide' for job examples

Prefer:

- default app: 'forj make:job <name>'
- named app: 'forj <app> make:job <name>'

Use typed payloads with small identifiers. For billing:send-invoice, SendInvoice is the payload and SendInvoiceJob is the definition. Use the definition to Enqueue and Register. Use New for per-delivery options. To inject a sender, add billing.SendInvoiceJob.Sender to appSet and accept queue.Sender[billing.SendInvoice]. Give each injected sender a distinct payload type. Use fake.Dispatcher() with the recording fake. When a handler needs dependencies, inject its service into registerJobHandlers and register the method in place of the standalone handler. Preserve existing HandleTask registrations for older jobs. Do not dispatch anonymous or untracked queue work.

Verify with 'forj build', Go tests and worker startup when useful. Check 'forj resources:list' or Atlas 'resource-inventory'.
`

// ScheduleDesign keeps generated schedules declarative across agent guidance and MCP.
const ScheduleDesign = "Set the name and one cadence in Define. Keep Handle(ctx) focused on the work and pass ctx to the injected service or job. Existing Name and Interval schedules remain supported."

const addSchedule = `
# GoForj Add Schedule

Use this skill when adding recurring work.

Inspect the owning App's schedules.go and wire/inject_schedules_app.go. If Atlas MCP is available, also check these tools:

- 'application-info'
- 'workflow-plan'
- 'registration-points'
- 'schedule-list'

Prefer:

- default app: 'forj make:schedule <name> --every <duration>'
- named app: 'forj <app> make:schedule <name> --every <duration>'

` + ScheduleDesign + `

Import the Project's internal/schedule package for the definition. Keep runtime registration in the generated Wire provider.

    // Define checks for overdue work once a minute.
    func (s *CheckSchedule) Define(def *schedule.Definition) {
        def.Name("tickets:check").EveryMinute()
    }

Use Every(90 * time.Second) for elapsed time, DailyAt("08:00").Timezone("America/Chicago") for a local time, or Cron("0 3 * * *") for a calendar expression. Add WithoutOverlapping() for process-local overlap prevention or Environments("production") to restrict registration. The framework binds Handle and adds inspection. Let the maker wire schedules.Defined in inject_schedules_app.go. On older runtimes, keep the shape produced by the maker.

Keep 'app/schedules.go' or 'app/<app>/schedules.go' declarative. A schedule should call a domain-owned method or dispatch an existing job. Schedules are not durable queues and schedule names are not locking mechanisms. Do not hide production schedules behind anonymous callbacks.

Verify with 'forj build', Go tests, and a schedule test. Atlas 'schedule-list' can also confirm registration when available.
`

const addEventWorkflow = `
# GoForj Add Event Workflow

Use this skill when publishing typed facts or adding subscribers.

Start by deciding whether the work is an event or a job. Use events for fan-out and facts. Use jobs when work must be durable, retried, delayed, or worker-managed.

Inspect the owning App's wire/inject_subscribers_app.go. If Atlas MCP is available, also check these tools:

- 'workflow-plan'
- 'registration-points'
- 'scenario-guide'

Prefer make commands:

- 'forj make:event <name>'
- 'forj make:subscriber <name>'
- use 'forj <app> make:*' when a named app owns the registration.

Publish from services, not controllers. Subscribers should delegate to services or dispatch jobs. Do not register subscribers in package init functions.

When an existing service gains a required publisher, update its Wire provider and its test constructors together. Use a test publisher to keep existing lookup and error cases covered.

When the generated test injector includes appSubscriberSet, exercise the actual subscriber through the App's event bus. Check the publish error and the downstream effect. A recorded attempt alone cannot prove delivery. Use a transport integration test for broker behavior.

Verify with 'forj build', 'go test ./...', and a test that observes the delivered event.
`

const addDataResource = `
# GoForj Add Data Resource

` + DatabaseSelection + `

Use this skill for repositories, models, migrations, database access, cache access, storage disks, or named data resources.

Inspect .goforj.yml, the App's migrations and 'forj resources:list'. If Atlas MCP is available, also check these tools:

- 'workflow-plan'
- 'database-connections'
- 'database-schema' when table shape matters
- 'resource-inventory'
- 'scenario-guide'

Keep durable data in the database. Use cache for temporary or derived data. Use storage for files and blobs. Do not import backend driver packages into services or repositories when generated managers or named accessors should own that boundary.

With Cache v0.8.0 or later, use cache.NewMemory() for an isolated unit test. Keep the configured cache from the generated manager in the App.

When a feature introduces a durable file category such as avatars, invoices, exports, or attachments, inspect existing resources and prefer a purpose-named storage resource when the category has distinct access, retention, or deployment policy. Inject its generated manager/accessor into the owning service; do not write directly to an incidental local directory.

` + MigrationPlan + `

For a new table, read goforj-migrations and run 'forj make:migration create_posts'. Use s.CreateTable and s.DropTable for the schema. ` + MigrationLayout + ` Reserve s.SQL for operations the DSL cannot express. Confirm the App and local connection, preview with 'forj migrate --dry-run' and apply with 'forj migrate'. Scope both commands when multiple Apps or connections exist.

` + NativeModels + `

` + QueryLayout + `

Register posts.NewService in inject_services_app.go. Read goforj-app-registration for the command and controller constructors.

Read the configured managers under 'internal/resources/'. Pass the caller context to operations such as 'disk.Put(ctx, path, body)' and 'profiles.GetString(ctx, key)'.


Verify with 'forj build', Go tests and App-specific migration or route commands when relevant. Use read-only Atlas schema inspection when available.
`

const wireRepair = `
# GoForj Wire Repair

Use this skill when 'forj build' or Wire reports missing providers, duplicate providers, type mismatches, or stale generated output.

Trace the missing or duplicate type in the build error to the constructor and its provider set under the owning App's wire directory. If Atlas MCP is available, use 'wire-diagnostics' and inspect:

- 'registration-points'
- 'project-layout'
- relevant 'read-doc-section' output from 'developer-tools/reading-wire-errors.md'

Fix the owning provider set, not generated output. Do not edit 'wire_gen.go'. Do not add nil guards around required constructor-injected dependencies. Required dependencies should fail fast when wiring is wrong.

Verify with 'forj build' and Go tests.
`

const debugRuntime = `
# GoForj Debug Runtime

Use this skill when investigating local runtime failures, missing routes, bad URLs, browser errors, logs, metrics, or Lighthouse/inspect behavior.

Check the selected App's configuration, 'forj resources:list', CLI help and local logs. If Atlas MCP is available, gather more evidence with:

- 'application-info'
- 'route-list', 'schedule-list', or 'command-list'
- 'read-log-entries'
- 'last-error'
- 'get-absolute-url'
- 'browser-logs'
- 'metrics-metadata'
- 'resource-inventory'

Reason with app/runtime identity. Do not guess ports, route registration, metrics labels, or scheduler state when Atlas can report them. Lighthouse is useful, but it is not the only observability surface.

Use normal runtime commands such as 'forj api', 'forj worker', 'forj scheduler', or app-prefixed equivalents only after identifying the runtime to inspect.

Verify fixes with 'forj build', Go tests, and the relevant runtime behavior.
`

const multiAppChange = `
# GoForj Multi App Change

Use this skill when a project has named apps or the task mentions an app such as marketplace, admin, backstage, or billing.

Choose the owning App from .goforj.yml and the app directory before generating or editing files. If Atlas MCP is available, confirm with 'application-info'.

Default app surfaces:

- 'cmd/app/main.go'
- 'app/'
- 'app/wire/'

Named app surfaces:

- 'cmd/<app>/main.go'
- 'app/<app>/'
- 'app/<app>/wire/'

Use 'forj <app> make:*' for generated artifacts owned by a named app. Do not write registration into the default app when a named app owns the route, command, job, schedule, subscriber, or repository.

Verify with 'forj <app> build' and the named App's tests. When available, use Atlas tools such as 'route-list', 'command-list', or 'schedule-list'.
`

const validateChange = `
# GoForj Validate Change

Use this skill before marking GoForj work complete.

` + GoReadabilityReview + `

` + DataAccessReview + `

` + HTTPValidationReview + `

If Atlas MCP is available, ask for 'validation-plan' with the task and selected App. Verify by running the smallest checks that prove the change:

- 'go test ./...'
- 'forj build' or 'forj <app> build'
- 'forj route:list' or Atlas 'route-list' for HTTP changes
- 'forj <command> --help' and a test invocation for command changes, or Atlas 'command-list' to check registration
- check the App's schedules.go and test the scheduled behavior, or use Atlas 'schedule-list' to check registration
- local logs and focused runtime checks, plus Atlas diagnostics when available

For GoForj framework render validation, render test projects in '/tmp', never inside the GoForj repo.

Do not treat a narrow green check as proof for a broad workflow. Match verification to the behavior changed.
`

const catalogSearch = `
# GoForj Catalog Search

Use this skill when an App needs lexical text matching, typed filters, facets, pagination, or highlights. Consider 'goforj.dev/search' for a portable typed index boundary. It provides literal all-terms lexical search, not vector or semantic search. Retain adequate database queries or an explicit existing search dependency when the task does not justify another index.

Inspect the owning App, existing imports, go.mod versions, supported generators, and library documentation before selecting a backend. Search roots and drivers are independently versioned modules: verify both pins and their minimum Go versions. When Atlas MCP is available, use 'search-docs' and 'read-doc-section' for the selected API. Use 'go list -m goforj.dev/search goforj.dev/search/driver/blevesearch' to check the modules selected for an embedded Bleve backend.

Keep an authoritative source such as database records or Markdown files. Build or rebuild the index from that source. When adding or deleting records, update the source first and decide when search results should reflect the change. An accepted Upsert receipt does not prove visibility: call Index.Wait with the caller context and inspect Outcome.State, including terminal failure and unknown outcomes, before promising a searchable update. Do not blindly retry an uncertain accepted write.

Declare searchable TextField values separately from filterable KeywordField values. Use typed Equal filters instead of concatenating category input into a backend query string. Apply authorization and visibility constraints on every query, including facets; a category filter is not authorization. Keep total precision and facet truncation metadata intact. Facet counts precede hit pagination. Use bounded offsets and limits plus explicit stable sort fields when pagination must be deterministic. Relevance scores are backend-specific and must not become portable application guarantees.

Highlight fragments contain untrusted Segment.Text even when Matched is true. Escape every segment using the UI's text rendering; add trusted markup only around escaped matched text. Never render backend fragments as raw HTML.

If the Project does not declare Search, inspect local CLI generate --help to confirm resource support before proposing component or generated-file changes. Do not guess a minimum version; preserve application-owned standalone package composition when the installed CLI lacks this resource. When adding lexical search to a GoForj Project with confirmed resource support, check the owning App in .goforj.yml. If Search is disabled there, enable it and run forj render from the Project root to install the App schema entrypoint and Wire providers. For a GoForj Project with Search enabled, prefer the generated 'searches.Manager' and purpose-named accessor such as 'Catalog()' over opening a driver in application services. Declare the owning App's schema in 'SearchDefinitions()' under 'app/search.go' or 'app/<name>/search.go'; environment settings choose backend/path/endpoint/auth. Run 'forj generate --search' after named resource declarations. Empty App definitions are inert. Copy the complete tools/search-provision/main.go example from the generated internal/resources/searches/README.md. Run 'go run ./tools/search-provision' from the Project root before starting an App that owns an unprovisioned index. For a named App, use its SearchDefinitions and ProvisionForApp with the App's environment prefix, as shown in that README. Keep bootstrap code outside the generated cmd/<app>/main.go, which forj render refreshes. Startup validates schemas and rejects drift. Keep rebuilds application-owned and stop the single Bleve owner before provisioning its path.

The generated inject_managers.go constructs *searches.Manager from the owning App's SearchDefinitions() and owns backend cleanup. Register your application constructor in app/wire/inject_services_app.go (or app/<name>/wire/inject_services_app.go for a named App). Wire supplies the existing manager. For a blog with a declared posts index, select it once:

    // NewService borrows the App-managed posts index.
    func NewService(searches *searches.Manager) *Service {
        return &Service{index: searches.Posts()}
    }

With Search v0.3.0 or later, bind the document type with posts := search.Typed[Post](s.index). Use posts.UpsertAndWait(ctx, id, post) when the next query must see the write. Use posts.Search(ctx, "first") to find matching posts. Keep separate receipts when the caller controls visibility checks.

Do not edit generated inject_managers.go, open another manager in the service, or pass the App into the service to reach Searches(). App.Searches() is for callers that already own the App, not the service injection path. Keep explicit provisioning in the standalone bootstrap and closing in framework cleanup. Bleve persistent indexes have a single process owner. Inspect supported make commands; do not invent 'make:search' or edit wire_gen.go.

Verify exact inclusions and exclusions, totals across multiple pages, category isolation, cancellation, and visible replacements after successful Wait using a real local backend. Test unsafe highlight input if rendering is added. A recording fake alone cannot prove backend matching or visibility.
`
