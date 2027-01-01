# Upgrade Notes

Follow the [GoForj upgrade guide](https://goforj.dev/getting-started/upgrading) for the upgrade workflow. Review the release notes for every version you adopt and use the copy of this file at your target tag.

When a release moves generated code into a framework package, remove each stock local copy as part of the upgrade. Follow the [component migration guides](docs/upgrades/) at the target tag to identify the old files, switch App-owned callers, and rerender. Keep any adapters the guide identifies. If a copy has custom behavior, port it and its tests first, or document the specific reason it must stay.

## Deployments with Docker Compose

Run `forj deploy --dry-run` from the Project root to review the production services. On the first deploy, specify an SSH host or use the prompt. Review and commit `deploy.yaml` so a teammate can select the same destination. Keep production credentials out of Git. Back up the host's `forj-deploy-state-<project>` volume alongside application data, databases and ingress certificates.

`forj use production` selects the target for this user and checkout across terminals. Check `forj use` before running a command that changes data. Run `forj use local` to return to local development. Source commands such as `forj build` and `forj dev` always run locally.

The CLI owns service commands such as `logs`, `ps` and `restart`. To run an existing App command with the same name, use its App prefix, for example `forj app logs`. If the App itself is named `logs`, run `forj -- logs --help`.

If an earlier preview saved a selection without a checkout identity, review the destination in `deploy.yaml`. Run `forj use production` to verify the target again or `forj use local` to clear the selection. A new clone at the same path starts local. With one shared target, `forj deploy` still defaults to that destination.

When updating a preview installation, change standalone bundle scripts to confirm the Compose project by name, for example `forj --confirm shop-production deploy`. Use the source checkout for changes to host-managed deployments. Before regenerating a preview GitHub Actions workflow, back up the old file, including any renamed copy. Keep only one workflow per target and preserve the generated deploy step ID.

If an earlier preview saved a relative bind or a file-backed service config or secret, export your settings before changing the override. Use `forj deploy:settings --target production --out "$HOME/shop-settings"` with a new private directory outside Git. Replace those mounts with named volumes or absolute paths on the Docker host in `deploy/production/compose.override.yaml` and redeploy. Inspection and shutdown stay available during repair.

If you tested an earlier deployment preview, preserve its original bundle, credentials and data before switching. The new CLI expects release history on the Docker host. It cannot import checkout history or infer ownership of existing volumes. Test the new deployment under a distinct Project or target name before moving traffic. Review old scripts for engine flags and checkout-specific paths. Use `--domain` for managed HTTPS. See [Deploy with Docker Compose](docs/context/compose-deployment.md) for recovery and automation.

## Handwritten SQL on models

Upgrade the CLI and the Project's `goforj.dev` dependency together before regenerating. Check `forj --version` and `go list -m goforj.dev goforj.dev/orm` from the Project root. If you replace `goforj.dev` with a local checkout, update that checkout too.

The CLI runs ormgen during `forj dev`. The App compiles `make:model` from its framework dependency. Both need to support ormgen v0.7.0. An older maker can refuse to update a `queries_gen.go` file marked `model SQL v2`.

If you use handwritten model queries, check for SQL files named after a table before starting development. For example, both `post.sql` and `posts.sql` can define methods on `PostQuery`. Keep the named statements in one file.

When you regenerate, a model `SELECT` returns a query so you can finish it like a typed read. Change `posts.Listed(ctx)` to `posts.Listed().All(ctx)` for `:many`. Use `.First(ctx)` for `:one`. Writes, statements beginning with `WITH` and standalone reports keep `ctx` first. A build using existing generated files needs no caller changes.

Use ORM v0.14.1 for nullable scanner fields on joined models. [Review Boolean parameters and nullable results](https://github.com/goforj/orm/blob/v0.14.1/GUIDE.md#regenerate-model-sql) before regenerating. Use the same CLI in development and CI. If you roll back, restore the previous generated files and their callers together.

## Database driver updates

Run `forj generate --db` with the upgraded CLI to refresh database imports and their module requirements. This also picks up GoForj SQLite v1.0.1 in Projects that already import the driver. A normal `forj build` can leave existing pins in place when generated imports are unchanged.

### PostgreSQL Boolean counts

When a Project builds with PostgreSQL support, the generated driver registration now imports `goforj.dev/orm/plugins/pgx`. Keep using typed filters such as `p.Published.Eq(flag)`. Check `internal/resources/database/connections_gen.go` after `forj build`. Projects with an active replacement for the ORM or pgx in `go.mod` keep the standard pgx registration.

The adapter applies to eligible pgx pools in the process. The first count binds the value. For repeated counts with one Boolean equality, PostgreSQL can plan separately for `TRUE` and `FALSE`. Database logs can show these values. To keep values bound, use the session returned by `db.WithoutAutomaticStatementReuse()`. Writes and transactions keep their usual bindings.

Sessions with an ORM logger also keep values bound. Generated Projects with the Metrics component attach a logger for database metrics and query traces, even when console query logging is off.

The adapter can retain up to 12 prepared statements per physical connection. See [Boolean counts with pgx](https://github.com/goforj/orm/blob/v0.14.0/SESSIONS.md#count-boolean-values-with-pgx) for the statement limits and driver checks.

## Authentication in new Projects

New Projects use `github.com/goforj/auth/authapp`. Applications with `internal/auth/service.go` keep their local implementation and wiring on render. Leave it in place until you have tested the migration on a copy of your database.

The API index follows controllers mounted in `app/routes.go`, including `authapp` and third-party packages. After switching controllers, run `forj build --api-index-strict`. Check the auth endpoints and cookie requirements in `build/openapi.json` before regenerating clients.

To opt in, compare your auth code with the library and port custom registration and profile behavior to the hooks in `app/wire/auth_options.go`. Move the old package out of the build, update App-owned routes, commands, schedules, Wire providers and tests to import `authapp`, then run `forj render`. Check every named App too. Render seeds the options file and additional migrations. Keep the original migrations and their history.

Stop old writers before running `forj migrate`. The new migrations invalidate pending reset links, email confirmations and OAuth callbacks. Users should request new links or restart sign-in. Test login, refresh, logout and recovery before resuming traffic. Rolling the schema back cannot restore invalidated links.

## Review environment defaults on every upgrade

A render can leave earlier defaults in Project-owned files. Compare the settings that changed between releases with `.env`, `.env.example`, environment-specific files, and deployment overrides. Use the previous template and Project history to distinguish stock values from deliberate overrides. Keep custom settings and flag any values whose purpose is unclear.

### Scheduler subprocess shutdown

GoForj v0.36.0 changed the generated default for `SCHEDULER_SUBPROCESS_SHUTDOWN_TIMEOUT` from `90s` to blank. A blank value inherits `APP_SHUTDOWN_TIMEOUT`. Older Projects can still request 90 seconds when the App allows only 30. The App caps cleanup at 30 seconds and logs `Shutdown timeout capped by app shutdown budget` at startup. Seeing this warning during migration preparation does not mean a migration failed.

Clear the old `90s` value only if it came from the template and the App still uses the default `30s` budget. Before editing a shared file, check every environment that inherits the setting. A deployment with a custom App budget could otherwise change its shutdown behavior.

```diff
-SCHEDULER_SUBPROCESS_SHUTDOWN_TIMEOUT=90s
+SCHEDULER_SUBPROCESS_SHUTDOWN_TIMEOUT=
```

After rebuilding an App with the scheduler enabled, run `forj about` or `forj <app> about` in the affected environment. After this change, the Runtime section should show `30s` for both settings. If you still see `1m30s (effective 30s)`, check which override supplies the old value.

<!-- When cutting a release, move the notes that ship with it under its version heading. -->

## v0.61.1

### Update authorization to v0.3.1

Install the CLI with `go install goforj.dev/forj@v0.61.1` and check `forj --version`.

Authorization-enabled Projects can adopt [authz v0.3.1](https://github.com/goforj/authz/releases/tag/v0.3.1) with `go get github.com/goforj/authz@v0.3.1`. Run `go test ./...` and `forj build` from the Project root. The framework now selects this patch when rendering authorization dependencies. Existing route rules, cache providers, table prefixes and migrations stay in place.

Direct SQL lookups now retain compiled role graphs and check the primary revision before reuse. After restoring a database, recreate store handles and rotate shared cache namespaces before serving requests. See the [cache guidance](https://github.com/goforj/authz/blob/v0.3.1/docs/administration.md).

## v0.61.0

### Check ORM field storage before adopting it

New database Projects use GoForj ORM v0.7.0. The framework's model maker runs ormgen v0.5.0. Existing models can keep their bindings and stored data.

Install the CLI with `go install goforj.dev/forj@v0.61.0` and check `forj --version`. The App compiles its model maker from the Project's framework dependency. Updating the CLI or refreshing Atlas alone does not change that dependency.

To use `Fields`, run `go list -m goforj.dev goforj.dev/orm` from the Project root. If the framework is older than v0.61.0, run `go get goforj.dev@v0.61.0`. If the ORM is older than v0.7.0, run `go get goforj.dev/orm@v0.7.0`. Run `forj atlas:update` to refresh the guidance.

Review [field storage](https://github.com/goforj/orm/blob/v0.7.0/README.md#compress-and-encrypt-fields) before converting existing hooks. The maker still generates hooks for `--encrypt` and `--compress`. Do not apply the same transform twice. Verify compatibility with existing rows and defaults before deploying a new encoding. Regenerate each affected model package with `forj make:model` and test full saves and typed patches.

## v0.60.0

### Refresh migration output

Install the new CLI with `go install goforj.dev/forj@v0.60.0` and check `forj --version`. Run `forj render --plan` from the Project root. Review the changes, then run `forj render` and `forj build`.

For Projects with a database, run `forj migrate --dry-run`. In a terminal, each group of migrations now starts with the App, connection and database. Redirected output keeps those details on each migration line. Scripts that parse maker output should check the new file and connection labels.

### Review raw SQL in transactions

When moving to `goforj.dev/orm` v0.6.0, check calls to `Raw` and `RawAs` inside transactions. They now reuse the transaction directly unless a `Before` or `After` hook requires a savepoint. Standalone calls keep their own transaction.

Return query and scan errors from the transaction callback. If you use `BindTx`, roll back the underlying `*sql.Tx` on error. Ignoring an error can leave a PostgreSQL transaction unusable or commit a write whose result failed to scan.

To recover and continue, wrap the operation in a nested `tx.Transaction`. Return the error from the inner callback so the ORM rolls back to the savepoint. Test that the failed operation leaves no changes and that the next query succeeds.

## v0.59.0

### Update authorization dependencies

For a Project generated with v0.58.0 and `rbac`, run `forj render --plan` with the v0.59.0 CLI. Review the plan, run `forj render` and check the selected versions with `go list -m github.com/goforj/authz github.com/goforj/authz/rbac/ormrbac`. New Projects use [authz v0.3.0 and ormrbac v0.1.0](https://github.com/goforj/authz/releases/tag/v0.3.0).

The version updates require no new database migration. Keep your existing authorization migration, route rules in `app/authorization_http.go` and cache settings in `app/rbac.go`. Run `forj build` and check the permissions in `forj route:list --json`.

## v0.58.0

### Enable authorization in an existing App

Existing Projects keep their current routes and dependencies until an App opts in. Add `authorization` for policies. For editable roles, also select `rbac` and a database. Run `forj render` from the Project root. Review the new App files and migration before running `forj migrate` or `forj <app> migrate`. Keep one migration owner for each shared database. Reconcile any existing role tables with the migration history first.

The renderer preserves App-owned providers. In an existing Web API App, change `ProvideRoutes` to return `DeclaredRoutes` and add the App's `AuthorizeRoutes` provider to `appHttpControllerSet` before marking protected mounts. Run `forj build` and inspect `forj route:list --json`.

New Projects use `internal/http/grants` to declare route requirements. For example, use `grants.Require("hello:read")` for `GET /api/v1/hello`. The generated resolver in an App with Auth and RBAC uses the verified account ID and the `"app"` scope. Choose the scope from verified membership when serving multiple workspaces. If you have an earlier resolver that returns empty grants, inject `roles *rbac.Store` into `AuthorizeRoutes` and return `roles.Grants(r.Context(), workspaceID, accountID)` after verifying both IDs. Keep any existing custom checks.

If you imported `github.com/goforj/authz/authzadmin`, change the import to `github.com/goforj/authz/rbac` and replace `authzadmin.` with `rbac.`. The package rename requires no schema change. Keep the current table prefix.

Rendering preserves existing `authorization_http.go` files. To adopt the current route API, replace `map[string]RouteAccess` with `grants.Rules`. Use `grants.Public()`, `grants.Authenticated()` or `grants.Require(permission)` for each value. Return `rules.Protect(groups, RequireDeclaration, resolve)` from `AuthorizeRoutes` with the result type `([]web.RouteGroup, error)`. The resolver now takes `authz.Permission` after `web.Context`. An empty permission means the route requires sign-in only. Remove the old `ProtectRoutes` helper and `RouteAccess` alias after updating their callers.

If you tried an earlier development version, review `NewRoles` in `app/rbac.go`. Existing providers can keep `WithCache` for shared effective grants. To cache active memberships instead, wrap the original ORM store with `rbac.NewCached` and supply a GoForj cache store. Keep revision checks enabled when separate processes can edit roles. Confirm a signed-in user loses access after revocation and a queued job checks again before writing.

## v0.57.0

### Move database Apps from GORM to GoForj ORM

Follow [Move an existing Project from GORM to GoForj ORM](docs/upgrades/orm.md) before applying the new database scaffold. This changes the connection API, generated model shape, transaction callbacks, auth providers and migration runner. Keep App-owned methods, persisted values and GoForj migration history intact. Use the native ORM instructions in place of earlier repository generation steps when crossing this boundary.

For an existing database Project, run `forj atlas:update --skills --no-global` with the target CLI on your PATH. This installs `goforj-orm` even when the Project still pins the previous release. Atlas replaces the stock repository instructions in `upgrading-goforj` and preserves surrounding Project guidance. Start a new agent session to load the updated skills.

New Projects record scaffold version `0.25.0` in `.goforj.yml`. Keep the original creation stamp in existing Projects.

### Use the CLI you invoke

Run `forj --version` to check the CLI that runs your commands. GoForj no longer installs or switches to another CLI based on the Project's `go.mod`. Go still uses that file to resolve App dependencies.

If your CI workflow relied on automatic CLI selection, install the intended CLI version before running `forj`. You can remove `GOFORJ_TOOLCHAIN` from scripts that use this release. Run `forj atlas:update` to refresh Project guidance, then restart your agent to reload Atlas.

### Check ORM transactions and custom keys

For Projects that already use GoForj ORM, run `go list -m goforj.dev/orm` after rendering. If the selected version is older than v0.4.1, run `go get goforj.dev/orm@v0.4.1`. You can keep the existing bindings and schema.

- Run one operation at a time on each transaction. Pass the innermost callback session into helpers. Overlapping calls can now return `orm.ErrTxBusy`.
- If only a pointer to your key type implements both `sql.Scanner` and `driver.Valuer`, remove manual encoding from named keys in filters and policy constraints. Pass an already encoded key as a plain driver value. Check which rows earlier writes affected. The [runtime update](https://github.com/goforj/orm/releases/tag/v0.4.1) cannot restore earlier data.

### Exercise event subscribers in HTTP tests

Run `forj render` to include the App's `wire/inject_subscribers_app.go` registrations in the isolated HTTP test graph. Remove test setup that repeats those registrations. Subscriber dependencies must resolve from the test graph. Replace external clients with local doubles before publishing events in tests.

The isolated bus invokes subscribers synchronously. A subscriber error can now reach the publisher. The recorder counts the attempt even on failure. Check the subscriber's effect separately, such as a queued job or notification.

### Run App job handlers in HTTP tests

Run `forj render` to refresh the test injector. For Apps with Jobs enabled, `app.New(t)` and `app.NewWithClock(t, clock)` now register the handlers from the App's `wire/inject_jobs_app.go`. Remove test setup that repeats those registrations. Wire must be able to construct each handler with the test App's providers.

After dispatch, check the error from `a.Jobs.Run(t.Context(), 0)` and assert the first job's effect. Each call runs one attempt. The test App starts no workers and skips worker middleware and automatic retries.

## v0.55.0

### Project CLI selection and Atlas routing

In v0.55.0, App commands and Atlas MCP use the `goforj.dev` version in `go.mod`. The first call may install that version into the user cache. For offline builds, preinstall a matching CLI. If your development or CI workflow replaces `goforj.dev` with a checkout or fork, select your trusted build with `GOFORJ_TOOLCHAIN=local`.

Run `forj atlas:update` and restart the agent to enable routing from another working directory. Use `--no-global` to skip user profile changes. The Project instructions and skills still work offline.

## v0.53.0

### Exporting traces and logs

Generated Apps use `goforj.dev/otlp` for HTTP/protobuf traces and logs. The exporter rejects batches larger than 64 MiB before compression.

Check your OTLP endpoint and TLS settings together. `OTEL_EXPORTER_OTLP_INSECURE=false` requires HTTPS for both signals, even if the URL starts with `http://`. The trace and log overrides are `OTEL_EXPORTER_OTLP_TRACES_INSECURE` and `OTEL_EXPORTER_OTLP_LOGS_INSECURE`. An HTTPS URL always uses TLS. A plaintext destination with a configured CA certificate, client certificate, or client key fails at startup.

If you enable export without a configured endpoint or a local Alloy destination, the default is `https://localhost:4318`. For a plaintext local receiver, set `OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4318` and remove conflicting TLS settings.

### Building Apps that export telemetry over gRPC

If you set `OTEL_EXPORTER_OTLP_PROTOCOL`, `OTEL_EXPORTER_OTLP_TRACES_PROTOCOL`, or `OTEL_EXPORTER_OTLP_LOGS_PROTOCOL` to `grpc`, include the `otlpgrpc` build tag when you adopt the updated telemetry files. Use `GOFLAGS=-tags=otlpgrpc forj build` or `go build -tags otlpgrpc ./cmd/app`. Include the tag in development and CI builds too. An HTTP-only binary rejects an explicit gRPC selection at startup.

Run `go test -tags otlpgrpc ./internal/inspects ./internal/logger` to check both transports. Projects that keep their original exporter imports continue to compile the original exporters.

## v0.52.0

New Projects record scaffold version `0.24.0` in `.goforj.yml`. Existing Projects keep their original creation stamp.

### Typed App commands

Upgrade the CLI and framework module together. Before rendering, [convert App-owned commands and help formatters](docs/upgrades/commands.md). Each App needs a `CommandList` method in its `commands.go` file, and each command needs `Define(*command.Command)`. The renderer preserves App-owned registrations. Old tag-based registrations alone cannot run with the new parser.

### Redis drivers and Queue v0.8.0

New Apps compile Redis support alongside the local drivers for Cache, Events, Queue, and Storage. They still start with memory, in-process events, the worker pool, and local files. Existing explicit `*_SUPPORTED_DRIVERS` lists keep their selections. To add Redis, include `redis` in the relevant lists, run `forj generate`, and rebuild. Set the corresponding `*_DRIVER=redis` at deployment.

### Drain existing Redis queues before upgrading

Queue v0.8.0 uses its own Redis keys under `forj:queue:v1:`. The driver name stays `redis`, but new workers cannot consume Asynq jobs. Old workers cannot consume new jobs either.

1. Pause producers and schedules. Keep the old workers running until pending and active jobs finish.
2. Check delayed jobs, retries, and archives with the old tooling. Let scheduled work finish or record what needs to be re-enqueued. Preserve any history you need.
3. Stop the old workers. Rerender with `forj render` and rebuild producers and workers together. Remove obsolete `QUEUE_SERVER_LOG_LEVEL` and `QUEUE_REDIS_LOG_LEVEL` settings. The App still honors `QUEUE_SHUTDOWN_TIMEOUT`.
4. Start the new workers, enqueue a test job, and verify completion before resuming producers and schedules. Re-enqueue outstanding work only once. Before rolling back, drain the new queues too.

Use a standalone Redis instance with persistence and a no-eviction policy for durable jobs. Keep evictable cache data on a separate instance. See the [Redis queue driver](https://github.com/goforj/queue/tree/driver/redisqueue/v0.8.0/driver/redisqueue) for operational limits.

## v0.51.0

### Redis drivers in generated Apps

New Projects use local drivers for cache, events and queues. Existing Projects keep their supported drivers. SQLite stays available alongside MySQL.

To reduce build size in an existing Project, check every environment and named resource before removing `redis` from `CACHE_SUPPORTED_DRIVERS`, `EVENTS_SUPPORTED_DRIVERS` or `QUEUE_SUPPORTED_DRIVERS`. Keep it in each list that needs Redis at runtime. For example, use `CACHE_SUPPORTED_DRIVERS=memory,redis` if development uses memory and production uses Redis.

After updating the framework and CLI, run `forj render` and `forj build`. For Apps with scheduled jobs, verify that `go list -m goforj.dev/scheduler/v2` reports v2.5.0 or later. Existing calls to `scheduler.NewRedisLocker` still work. Keep the same locker across workers for a job because `NewCacheLocker` uses different lock keys.

### Custom web contexts and templ starters

[Web v0.13.0](https://github.com/goforj/web/releases/tag/v0.13.0) adds htmx request helpers. Handlers that accept `web.Context` keep working. If the Project implements that interface itself, add the five methods in `web.HTMX`. Forward `IsHTMX`, `HTMXTarget`, `IsHTMXHistoryRestore`, `IsHTMXTarget` and `HTMXRedirect` to the wrapped context. Regenerate mocks or use `webtest.NewContext` in handler tests. Run `go test ./...` in each affected module.

The templ starter keeps dashboard and frontend edits across `forj render`. When auth or its dependencies change, the default App refreshes its controller, controller tests and navigation only if each file matches a stock starter variant. Check customized and older versions of these files manually. If the controller still uses the public starter's `fallbackUserData()` path after enabling auth, keep custom routes and wire the session check into `renderAppPage` before rerendering. Verify that signed-out visits redirect to `/login` and signed-out htmx searches receive `HX-Redirect: /login`.

To adopt the fragment helper, use `r.IsHTMXTarget("post-list")` inside the same session check as the full page. Preserve the response's `Vary` headers. Check a direct GET, a matching fragment request and Back navigation after filtering posts.

## v0.50.0

### HTTP client

GoForj now selects [httpclient v0.5.0](https://github.com/goforj/httpclient/releases/tag/v0.5.0). Run `forj render` to update the stock health command. The monitoring demo uses `req` directly for its Chrome profile and HTTP/1 fallback. Projects without those demo checks no longer need that transport for health probes.

If your Project imports `goforj.dev/httpclient`, migrate custom callers and tests in the same change. Chain settings on the client, for example `httpclient.New().BaseURL(baseURL).Timeout(timeout)`. Keep request-specific settings local with `request := client.Bearer(token)`, then call `request.Send(ctx, method, path)`. The old option arguments no longer compile. Check custom templates and any local copies of the health command or monitoring service.

Review [redirect, tracing, and transport changes](https://github.com/goforj/httpclient/blob/v0.5.0/docs/migration/from-v0.4.md). The default client follows same-origin redirects only. Replace `HTTP_TRACE` with explicit tracing or dumps where needed. Run `go mod tidy`, `go test ./...`, and `forj build` after migrating.

## v0.49.0

### SQLite driver

SQLite database connections now use `goforj.dev/sqlite` v1.0.0 and its `goforj.dev/sqlite/gorm` adapter. Run `forj render` with the upgraded CLI to refresh generated database imports, then run `go mod tidy`, `go test ./...`, and `forj build` in the Project. Keep `DB_DRIVER=sqlite`, existing database files, and custom DSNs unchanged. The `_pragma` query parameters and `DB_SQLITE_FOREIGN_KEYS` setting still apply.

For Project-owned GORM code, replace `github.com/glebarez/sqlite` with `goforj.dev/sqlite/gorm`. The package name remains `sqlite`, so `sqlite.Open(dsn)` calls stay the same. For direct `database/sql` callers, import `goforj.dev/sqlite` and use `sql.Open(sqlite.DriverName, dsn)`. Its registered driver name is `goforj-sqlite`. Keep framework configuration values as `sqlite` or `sqlite3`. Update custom templates and tests too, then remove unused Glebarez requirements with `go mod tidy`.

## v0.48.0

### Typed queue jobs

Upgrade the CLI and framework together. Use `goforj.dev/queue` v0.7.0 or later and `github.com/goforj/wire` v1.4.0 or later. Update pinned Wire commands in CI and install the matching generator with `go install github.com/goforj/wire/cmd/wire@v1.4.0`. Run `forj render` to refresh the generated manager bindings. Keep named queue accessors, including `manager.Enqueue()`, unchanged.

For a shared sender, add `billing.SendInvoiceJob.Sender` to the App's provider set and accept `queue.Sender[billing.SendInvoice]` in consumers. Register the worker with `billing.SendInvoiceJob.Register(queueManager, service.HandleSendInvoice)`. Remove a forwarding constructor or interface binding only after migrating its callers. Wire needs a distinct payload type for each injected sender. For two jobs with identical fields, declare separate named types instead of aliases. In tests use a function literal or `billing.SendInvoiceJob.Sender(fake.Dispatcher())`.

New jobs use the action name for the payload and the `Job` suffix for the definition. For example, `forj make:job billing:send-invoice` creates `billing.SendInvoice` and `billing.SendInvoiceJob`. If either name already exists in the package, choose a different action name. Leave existing job structs in place unless you are migrating them explicitly. Do not rerun the generator over customized job files.

Existing `Dispatch`, `HandleTask`, and `queue.Message` handlers continue to work. Keep their registrations when adding new jobs. To migrate one job, keep its job name, JSON field tags, and delivery options. Use the same `queue.Define[Payload]` value for `Enqueue` and `Register`, then run `forj build` and test delivery of a previously queued payload. Keep raw message handlers for non-JSON payloads or access to delivery metadata.

### Use Cache v0.8.0, Feature v0.3.0 and Search v0.3.0

Run `forj render` with the upgraded CLI from the Project root. Review `go.mod` for the components you use. Keep Cache drivers on v0.8.0 and the Bleve driver on v0.3.0 alongside their root modules. If you use local replacements, update those checkouts too. Run `go mod tidy` and `go test ./...` in each affected module, then `forj build` for the default App and `forj <app> build` for each named App.

Existing calls still work. These library updates require no environment changes, cache flush, flag file edits or index rebuild. The following changes are optional.

- In isolated tests, replace `cache.NewCache(cache.NewMemoryStore(ctx))` with `cache.NewMemory()`. Keep the configured manager in application services.
- For fixed flag definitions, use `feature.NewMemory(ctx, flags)`. Keep the generated evaluator for file refresh and named resources.
- For a blog with a `posts` index, wrap the existing handle with `posts := search.Typed[Post](manager.Posts())`. Call `posts.UpsertAndWait(ctx, id, post)` when the next query must see the write. Keep separate receipts for asynchronous work. The manager still closes the index.

See the generated guides under `internal/resources/caches`, `internal/resources/features` and `internal/resources/searches` for examples.

### Read settings with Env v3

This CLI generates imports of `goforj.dev/env/v3`. Existing environment files, key names, and loading order stay the same.

1. If you use a local Env checkout, update the path in `render.module_replaces` and point it to a v3 checkout. Run `forj render` with the upgraded CLI. Review the changes to generated resource managers and `go.mod`.
2. In Project-owned code and custom templates, change `goforj.dev/env/v2` imports to `goforj.dev/env/v3`. Replace `env.GetInt("PORT", "8080")` with `env.Get("PORT", 8080)`, `scope.GetBool("TLS", "false")` with `env.Get(scope.Key("TLS"), false)`, and `env.MustGet("TOKEN")` with `env.MustGet[string]("TOKEN")`. Use the [Env migration guide](https://github.com/goforj/env/blob/v3.0.0/UPGRADING.md) for other scalar types, function references, and changes to panic messages.
3. Run `go mod tidy` and `go test ./...` in each changed module. Run `forj build` from the Project root. Check inherited settings with both an empty override and an explicit zero. Dependencies can still require v2 indirectly. Keep dotenv loading in one place because each major version tracks reload state separately.

### Upgrade encrypted fields to Crypt v2

Crypt v2 requires Go 1.27, which this framework already uses. Keep `APP_KEY` and `APP_PREVIOUS_KEYS` unchanged. Existing ciphertext remains readable with the same keys and encoding.

Check every App and custom template for `github.com/goforj/crypt` and `goforj.dev/crypt`. Include encrypted model hooks and notification repositories. If a Project has no direct callers, skip the code changes. Dependencies can still use v1.

Update any local Crypt entry in `render.module_replaces` to `goforj.dev/crypt/v2` and a v2 checkout. Review the target CLI's render plan and apply the generated changes in a disposable Project copy. Check `go.mod` in each affected module.

In App-owned code, import `goforj.dev/crypt/v2`. Match the read type to the original write.

| Crypt v1 | Crypt v2 |
| --- | --- |
| `crypt.Decrypt(token)` | `crypt.Decrypt[string](token)` |
| `crypt.EncryptJSON(prefs)` for a struct or map | `crypt.Encrypt(prefs)` |
| `crypt.DecryptJSON(token, &prefs)` | `prefs, err := crypt.Decrypt[Preferences](token)` |
| `crypt.NewFromEnv()` | `crypt.FromEnv()` |
| `crypt.GenerateAppKey()` | `crypt.GenerateKey()` |
| `crypt.NewFromKey(key)` | `crypt.New(key)` |

For notification settings stored as a JSON object, replace the manual JSON conversion with `crypt.Encrypt(settings)` and `crypt.Decrypt[map[string]string](token)`. Preserve the existing handling of nil maps and blank records.

For top-level strings or byte slices written with v1 `EncryptJSON`, preserve the JSON encoding with a defined type such as `type JSONString string` or `type JSONBytes []byte`. Use that type for both reads and writes. See the [Crypt migration guide](https://github.com/goforj/crypt/blob/v2.0.0/README.md#upgrade-from-v1) for examples and key file helpers.

Inspect App-owned models separately. Edit customized hooks by hand. For stock hooks, repeat the original command with every `--encrypt` and `--compress` selection, for example `forj make:model invoices --package billing --encrypt delivery_note,payload --compress payload`. The generator replaces `BeforeSave` and `AfterFind`. Compressed fields use `crypt.Decrypt[[]byte]` before decompression. If custom methods still call v1, alias that import and update those calls before regenerating.

Run `go mod tidy` and `go test ./...` in each changed module, then `forj build` at the Project root. Verify that representative stored values decrypt, including records written with previous keys. Save and reload a new record. Report any unverified formats without printing keys or decrypted values.

## v0.47.11

With `dev.down_on_exit` enabled, Ctrl+C in `forj dev` now stops generated Compose services and keeps the containers and network for reuse. The CLI recognizes the existing generated `Docker Compose Down` task without a rerender. Keep that task in `.goforj.yml` so `forj down` can remove containers and networks. Preserve custom teardown commands.

For Projects with the generated Grafana stack, review the Compose diff after `forj render`. Grafana can now start alongside its data sources. If a script starts only the `grafana` service and expects its backends to start too, use `docker compose --profile grafana up -d` for the stack.

## v0.47.1

### CLI help imports

Generated Apps now import `goforj.dev/cli/help`. Your existing `goforj.dev/clihelp` imports continue to work. Run `forj render` with the upgraded CLI to update generated imports and the framework dependency. If you replace the framework with a local checkout, update that checkout first. In App-owned code, you can switch the import and change the qualifier from `clihelp` to `help`, keeping the same formatter.

## v0.47.0

### Move an existing Project to the new Go module paths

Install the matching CLI with `go install goforj.dev/forj@v0.47.0`. Projects staying on v0.46.1 can keep their GitHub imports and their existing CLI.

1. In the Project's Go files, custom templates, and tools, replace the framework prefix `github.com/goforj/goforj` with `goforj.dev`. For example, `github.com/goforj/goforj/clihelp` becomes `goforj.dev/clihelp`. The framework CLI's own wiring package moved to `goforj.dev/cli/wire`. App-owned wiring stays in `app/wire`.
2. Switch the standalone libraries used by the Project to their tagged `goforj.dev` paths, including imported drivers. For example, use `goforj.dev/web` and `goforj.dev/cache/driver/rediscache`. Preserve major-version suffixes such as `/env/v2` and `/scheduler/v2`. When moving `github.com/goforj/str/v2` to `goforj.dev/str/v3`, change whitespace trimming from `Trim()` to `TrimSpace()` and check other calls against the [str v3 migration guide](https://github.com/goforj/str/blob/v3.1.0/MIGRATING.md). Keep `github.com/goforj/wire`, `github.com/goforj/execx`, and `github.com/goforj/null/v6` at their existing paths.
3. Update matching module names in `go.mod` and in any `render.module_replaces` entries in `.goforj.yml`. Set the framework requirement to `goforj.dev v0.47.0`. For each library requirement you rename, select a tag that declares the new module path. Apply the same changes to any nested app or tooling modules.
4. Run `forj render`, `go mod tidy`, `forj build`, and `go test ./...` from the Project root. Run tidy and tests from each nested module as well. Check that `go list -m goforj.dev` reports the target release and that each named App builds with `forj <app> build`.

Git remote URLs and GitHub source links stay the same. The renderer preserves the creation stamp in an existing Project's `.goforj.yml`.

## v0.46.0

### Bind writable fields in Web API Apps

To adopt field-first binding in an existing App, update the Project dependencies from its root.

```sh
go get github.com/goforj/web@v0.9.0 github.com/goforj/validation@v0.3.0
```

Declare the fields clients can write with `input.Define`, then pass the declaration to `web.BindValid` in the handler. The returned model is ready for the repository. Existing handlers can adopt binding individually.

### Atlas ships with the CLI

Upgrade `forj` and run `forj atlas:update` to refresh an existing Project. The update also removes the startup requirement from the Atlas entry in Codex configuration. Codex can open the Project when the CLI is missing from the agent environment. Install the CLI there to enable MCP tools.

Go applications importing `github.com/goforj/atlas` can keep their pinned standalone version. GoForj maintains new Atlas functionality inside the CLI. Use `forj atlas:*` commands for installation and evaluation, or connect to `forj atlas:mcp` for Project inspection.

### Share a transaction across repositories

Update the Project's framework module and CLI to the release containing this change, then run `forj render` to update `internal/resources/database`. Newly generated repositories participate in `Connections.Transaction` when you pass the callback context to their methods.

For each existing repository that should participate, replace the body of its `connection(ctx)` helper with `return r.db.For(ctx).Default()`. For an App-owned query that uses a named connection, use its generated accessor, such as `r.db.For(ctx).GetAnalytics()`. Direct calls to `Default()`, `Connection(name)`, or an unscoped named accessor use the pool outside the transaction. Finish all transactional work before returning from the callback.

The built-in auth repositories open their own database handles, and some auth operations also update the cache. Call them outside this callback. A rollback covers only SQL executed through the scoped connection.

Verify the change with a test that writes through two repositories, returns an error from the second write, and checks that the first write rolled back.

### Use the embedded API reference

API-enabled Apps can replace the Scalar CDN viewer with the read-only GoForj reference and serve their OpenAPI document from the binary. From the Project root, install the CLI and select the matching framework version. Keep any later version you already use.

```sh
go install github.com/goforj/goforj/cmd/forj@v0.46.0
go get github.com/goforj/goforj@v0.46.0
```

If the App still registers the Scalar viewer or uses the old generated Swagger files, run `forj render --only openapi`. The scoped render updates HTTP registration and installs the file embed for each API-enabled App. It uses the dependency already selected in `go.mod`. If the App already imports `github.com/goforj/goforj/openapiui` and embeds its document, skip the render for viewer-only fixes.

Run `forj build` for the default API App and `forj <app> build` for each named API App. Review and commit the generated changes, including `cmd/<app>/openapi_gen.go` and `cmd/<app>/openapi.json`. Remove `OPENAPI_SPEC_PATH` from deployments that should use the embedded document. Keep it when the deployment deliberately serves a separate file.

Start the rebuilt App. With the reference enabled, open `/openapi` and check that `/openapi/doc.json` contains its routes. Existing `/swagger` links and documentation enablement settings still work. Use an API client to send requests.

### Share the in-process HTTP test client

API Apps can remove their stock `internal/testhttp` package. The [HTTP test client migration guide](docs/upgrades/testhttp.md) covers direct imports and custom methods. Keep the App facades under `internal/testing`.

### Go migrations

Before rerendering a database-backed Project, inventory its SQL migrations, including App-owned edits and driver variants. Port each migration under its existing history name and retain the engines where that name was recorded. The [migration upgrade guide](docs/upgrades/migrations.md) shows how to translate DDL and backfills, preserve rollback behavior, and verify the result on fresh and previously migrated databases.

### Move runtime providers out of App service registrations

Starting with scaffold version `0.22.0`, GoForj supplies the lifecycle registry and timeout policy in the framework-owned `inject_services.go`. Before the first render with the target CLI, migrate the default App and each named App. Leaving a second provider for either type in the App's Wire graph causes a multiple-bindings error.

1. Open `app/wire/inject_services_app.go` and each `app/<name>/wire/inject_services_app.go`. Start at `appSet` and follow any nested provider sets. Remove the stock registrations for the App package's `NewLifecycleRegistry` and `runtime.NewTimeouts`. Remove imports made unused by those edits. Keep the constructor definitions and all App service registrations. For example, a blog App keeps its posts service.

   ```diff
    var appSet = wire.NewSet(
   -    app.NewLifecycleRegistry,
   -    runtime.NewTimeouts,
        posts.NewService,
    )
   ```

2. If a different provider returns `*LifecycleRegistry` from the App package or `*runtime.Timeouts`, inspect its behavior before removing the registration. Move custom lifecycle construction into the App-owned `NewLifecycleRegistry` in `app/lifecycle.go` or `app/<name>/lifecycle.go`. Wire can inject its parameters. For a timeout override that only sets durations, configure the corresponding `APP_SHUTDOWN_TIMEOUT`, `QUEUE_SHUTDOWN_TIMEOUT`, `SCHEDULER_SUBPROCESS_SHUTDOWN_TIMEOUT`, or `SCHEDULER_COMMAND_TIMEOUT` for the process. If these settings cannot reproduce a custom policy, keep the override and report the behavior that needs a migration decision before proceeding.
3. Run `forj render`. Confirm the generated `inject_services.go` includes `appSet` and both stock constructors. Build the default App with `forj build` and each affected named App with `forj <name> build`. Run `go test ./...` and any tests covering custom startup or shutdown behavior.

### Lighthouse runtime

Lighthouse now accepts loopback connections by default, including agent WebSockets. If you use remote agents, container port publishing, or a reverse proxy, set `LIGHTHOUSE_ALLOW_REMOTE=true` on the server and restart the App. See [Connect to Lighthouse](docs/upgrades/lighthouse-ui.md#connect-to-lighthouse).

The framework now owns the console, dashboard, agent transport, resource commands and benchmarks. Before rendering an existing Project, archive `internal/lighthouse` and the obsolete jobs and scheduler files listed in the migration guide. The renderer reports any remaining paths so you can preserve local edits. To keep a custom dashboard, place its compiled files under `internal/http/lighthouse-ui` before rendering. See [Migrate the local Lighthouse package](docs/upgrades/lighthouse-ui.md#migrate-the-local-lighthouse-package).

### SQL query fingerprints

Projects with database metrics can remove the stock fingerprint helpers and their tests. If App code calls the private classifiers in the generated database logger, migrate those calls before rendering. The [fingerprint migration guide](docs/upgrades/fingerprint.md) covers both changes.

### Built-in make commands

New Apps import the built-in generators from the framework. The selected App still owns the generated controllers, commands, models, and registrations. Commands such as `forj admin make:controller invoices` and their flags work as before.

The generated `RootCmd` embeds `MakeCommands` alongside the App-owned `Commands`. Existing field access such as `root.MakeControllerCmd` still works. If your code constructs `RootCmd` directly, pass `NewMakeCommands(...)` as the second argument to `NewRootCmd` and remove the individual maker arguments. Pass the App's database connections to `NewMakeCommands` when the App enables a database. In a keyed `RootCmd` literal, set the `MakeCommands` field to the group instead of setting individual maker fields on the root.

#### Remove the local `internal/makecmd` package

If the Project already has a handwritten `app/make_commands.go`, rename it before rendering. The same applies to `app/<name>/make_commands.go` in a named App. The CLI reports the conflicting path before writing files.

From the Project root, check for local edits and render with the new CLI.

```sh
git status --short -- internal/makecmd
forj render
```

A successful full render updates the App command imports, regenerates Wire, and removes `internal/makecmd/` when every file matches the shipped scaffold and no Go source still references it. Review the deletions alongside the changes under `app/` and `go.mod`.

If the directory remains, find consumers of the old package.

```sh
rg -n -F "$(go list -m)/internal/makecmd" --glob '*.go' .
```

For code that uses a built-in maker, switch the import to `github.com/goforj/goforj/makecmd`. This includes the model maker. If you construct it yourself, pass `connections.DefaultSQL` to `makecmd.NewModelCmd`. Run `forj render` again after updating App-owned callers. It regenerates `wire_gen.go` and can now retire the unused package.

If render reports a customized or unrecognized file, compare the local package with the scaffold from your previous CLI. Restore stock content for changes you intend to discard. To keep custom behavior, move the package to a Project-owned path such as `internal/custommakers`, update references to its old import path, and give your custom command a distinct CLI name. Register it in `app/commands.go` and `app/wire/inject_cmd_app.go`, or the corresponding files under `app/<name>/` for a named App. Rerun `forj render`.

For a tracked copy that you have reviewed and explicitly chosen to retire by hand, use `git rm -r -- internal/makecmd` once the import search is clear and any custom code has been moved. Verify the result and commit the wiring changes together with the deletions.

```sh
test ! -e internal/makecmd
forj build
forj make:command --help
```

## v0.45.5

### Resource layout settings

New Projects use `internal/resources` and omit the `resource_layout` key from `.goforj.yml`. Existing settings still load.

If your Project already uses `internal/resources`, removing the old key is optional. From the Project root, run `forj resources:migrate --diff` to preview the cleanup, then run `forj resources:migrate --apply` to remove the key. If your Project still uses flat resource packages, follow the [resource package migration](#internal-resource-packages).

## v0.45.4

### Editor opening is opt-in

File-generating `make:*` commands print their output paths. Pass `--open` to open a file for one run. Set `FORJ_MAKE_OPEN=auto` to keep automatic opening in interactive terminals outside CI. Existing `--no-open` flags continue to override your preference.

Existing Projects pick up the default when you refresh the generated files under `internal/makecmd`. Review `forj render --plan` with the target CLI. Render a disposable copy and review the changes before bringing them back, then run `forj build`.

## v0.45.3

### Model repository methods take context

New repositories created by `forj make:model` take `context.Context` as the first argument to `Builder`, `ByID`, `GetWhere`, `All`, `FirstWhere`, `Create`, `Update`, `DeleteByID`, and `DeleteWhere`. Queries and writes use the caller's cancellation and deadline. If the context is already canceled, the method returns before looking up a connection.

Before generating new models in an existing Project, refresh `internal/makecmd/model.tmpl`. Run the target CLI's `forj render` in a disposable copy and review the diff before bringing the template back. For a template-only update, review `templates/internal/makecmd/model.tmpl` at the target tag and apply its changes to the Project's copy. `forj build` embeds the template already in the Project.

Existing Project repositories keep their signatures when you update the CLI, render, or rerun `make:model`. To adopt the new signatures, update the repository and its callers together:

1. Remove the repository's stored context and clone method. Add `ctx context.Context` as the first parameter to database methods, including any custom query helpers that used the cloned repository. Pass it to the connection helper. Check `ctx.Err()` before looking up the connection, then use `conn.WithContext(ctx)` on the selected GORM connection. Keep existing query logic, transaction handles, hooks, and constructor registrations.
2. Replace `repo.WithContext(ctx).ByID(id)` with `repo.ByID(ctx, id)` and `repo.WithContext(ctx).Builder()` with `repo.Builder(ctx)`. For calls through a previously bound repository variable, pass its context at each operation. Thread the caller's context through controllers, services, jobs, commands, and schedules. Use `t.Context()` in tests when available.
3. Update repository interfaces, method values, test doubles, and callers that previously omitted context. Update any architecture tests that assert the generated method signatures. Run `forj build` and `go test ./...`. Exercise the affected queries and transactions with the Project's integration tests.

Direct GORM calls keep `db.WithContext(ctx)`, including calls that start a transaction. This change requires no database schema migration.

## v0.45.0

### Internal resource packages

New Projects put configured resource packages under `internal/resources`. For example, import `example.com/shop/internal/resources/caches` for the Cache manager. Import `example.com/shop/internal/resources/eventbus` for the configured event bus. Domain events and subscribers can live in `internal/events` or their owning domain packages.

GoForj v0.44.1 is the last release that renders the flat resource layout. Keep that CLI pin while preparing an existing Project for the layout upgrade. If its generated makers predate v0.44.1, review your changes and render the Project with that release first. Before that intermediate render, compare framework-managed files with their output from the previous renderer. Move added methods and tests into Project-owned files. For edits inside generated structs, methods, routes or Wire constructors, preserve the App diff against the old scaffold and reconcile it with the new scaffold. Check the authentication flows and runtime services that rely on those edits. Compile and test the App after the intermediate render. The new CLI requires migration before `forj build`, `forj dev`, `forj render`, or `forj generate` can refresh a flat layout.

Stop the App and dev watcher. Run `forj resources:migrate --diff` from the Project root with the target CLI. Review the source diff and resolve any ownership conflicts. Run `forj resources:migrate --apply` to publish the changes. The CLI builds the staged Go project and compiles its tests before publication. It prepares missing scaffold frontend embeds in staging. Run the normal App build after migration to produce the frontend assets.

The migration stops if a package split could change the order of initialization in retained source. Move the indicated initialization into a separate application package and rerun the preview. If the Project has a `go.work` file, the staged build also checks its workspace modules. Keep `GOWORK=off` if you build in module mode.

If publication is interrupted, wait for the applying process to stop, then run `forj resources:migrate --recover` from the Project root. Recovery checks the current and saved file states before restoring the original layout. Physical database, queue, cache, search, and storage data keep their existing locations.

Removing an App preserves shared Mail and database packages for existing Project code. App-local registration and Wire files retire with the App.

## v0.44.1

### Web middleware imports

GoForj uses Web v0.8.0. In application-owned Go files, import `github.com/goforj/web/middleware` and use the `middleware` qualifier. Render the Project to update framework-owned HTTP files, then run `go test ./...`. [GoForj v0.44.1 release](https://github.com/goforj/goforj/releases/tag/v0.44.1)

## v0.43.1

### Customized App launchers

Standalone commands can stay under `cmd/`. If `forj render --plan` reports a conflict at `cmd/<name>/main.go`, that path belongs to a configured or discovered App. GoForj stops before rendering or removing the App. Move custom startup code into the App's registration or lifecycle files. If a standalone command shares the App's name, rename the command before rendering again.

## v0.43.0

### Cache and Events operations take context

GoForj uses Cache v0.6.0 and Events v0.3.0. Pass context directly to cache operations and event calls. For example, use `app.Cache().GetString(ctx, key)` and `app.Events().Default().Publish(ctx, event)`. Lock acquisition and release also take context.

Run `forj render` to refresh framework-managed code, then update application-owned calls and test doubles. When regenerating Events, GoForj updates the original event transport scaffold. If you customized that file, update its bus methods and forward the caller context to the Events library.

### Queue dispatch takes context

Pass the caller's context to `app.Queues().Dispatch(ctx, job)` or a named Queue's `Dispatch(ctx, job)`. Generated Queue managers send trace metadata to the worker and continue to use legacy delivery envelopes while producers and workers roll forward. Shut down old SQL workers before starting new SQL workers. Follow the [Queue delivery migration guide](https://github.com/goforj/queue/blob/main/docs/direct-delivery-migration.md) for driver-specific rollout steps.

## v0.42.0

### Go 1.27 and the outbound HTTP client

Install Go 1.27 or newer before upgrading the CLI and rebuilding generated apps. GoForj now uses `github.com/goforj/httpclient` v0.2.0, which uses Go 1.27 generic methods for typed responses.

Refresh the generated health command and demo monitoring code with `forj render` and rebuild. Application-owned code can migrate separately. To adopt httpclient in an app, pass the caller's context as the first argument, for example `client.Get[Order](ctx, path)`. See the [httpclient migration guide](https://github.com/goforj/httpclient/blob/main/docs/migration/from-httpx.md) for package-level calls and existing Httpx versions.

## v0.41.0

### Storage operations take a context

GoForj v0.41.0 pins the Storage modules to v0.15.0. If your Project pins Storage modules directly, update them together. Pass the caller's context to each operation, such as `disk.Get(ctx, path)` and `disk.Put(ctx, path, contents)`. Replace calls to `disk.WithContext(ctx)` with a context argument on the operation. Constructors and file counting use `storage.Build(ctx, cfg)` and `storage.CountFiles(ctx, disk, path)`. Object streaming uses `OpenObject`, `PutObject`, and `WalkObjects` with the context as the first argument. For logical paths, pass the generated disk to `storage.ReadStream`, `storage.WriteStream`, or `storage.GetWithLimit`. Check driver support in the [Storage reference](https://github.com/goforj/storage#streaming).

Refresh framework-managed storage providers with `forj render` and rebuild. Update application-owned calls, custom drivers, and test doubles to the new signatures.

## v0.37.0

### Contextual application logs in Grafana

Grafana projects now include Loki, Alloy, and a provisioned Logs Overview. Updating the CLI, running `forj render`, and rebuilding the app and generated stack enables local log export when `APP_ENV=local` and the `grafana` profile is active. Review scaffold ownership before a full render. Application logging APIs stay available, and existing console and Lighthouse deduplication remain in place.

Use `appLogger.WithContext(ctx)` to associate log records with the active OTel trace and span. HTTP access logs bind their request context automatically. External export happens before presentation deduplication, preserving individual events across executions.

Alloy now receives both signals on the existing host ports `14318` and `14317`, using the same `TEMPO_OTLP_HTTP_PORT` and `TEMPO_OTLP_GRPC_PORT` overrides. Generated container apps use `alloy` as their local receiver. Tempo retains its query API and internal OTLP receiver. Loki adds query port `13100` (`LOKI_HTTP_PORT`) and a separate named volume with seven-day retention.

Explicit `OTEL_LOGS_EXPORTER=none` keeps logs local to existing outputs. Remote logs require `OTEL_LOGS_EXPORTER=otlp` or `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT`; an existing generic trace endpoint does not silently enable remote log export. Production, staging, and tests have no automatic log destination. `OTEL_SDK_DISABLED=true` disables both signals.

OpenTelemetry API and SDK pins move from 1.45 to 1.47 for the stable Logs API and SDK. They require Go 1.26 or newer. The generated logging README documents bounded batching, dropped-record behavior, flush deadlines, and the application's responsibility for exported log contents.

Standard `OTEL_BLRP_*` settings tune the queue, batch size, export interval, and timeout without editing generated code. The local Loki configuration leaves room for the bridge's bounded nested metadata, avoiding rejection by Loki's smaller upstream defaults.

### Grafana receives local traces automatically

Projects with Grafana, Observability, and Docker now render Tempo, a provisioned trace datasource, and Traces Overview. After updating the CLI and reviewing scaffold ownership, run `forj render`, rebuild the app, and start the generated stack with `docker-compose up -d --build`. The existing `grafana` Compose profile includes Tempo. No datasource setup is needed.

With `APP_ENV=local` and that profile active, apps send traces to Tempo automatically. Explicit OTLP endpoint settings keep their existing destination, and `OTEL_TRACES_EXPORTER=none` keeps export disabled. Staging, production, and test processes have no automatic destination. This is a local runtime behavior change for existing Grafana projects after regeneration, not an API or persisted-data migration.

Tempo adds host ports `13200` (query), `14317` (OTLP gRPC), and `14318` (OTLP HTTP). Override them with `TEMPO_HTTP_PORT`, `TEMPO_OTLP_GRPC_PORT`, and `TEMPO_OTLP_HTTP_PORT`; host apps follow the ingestion overrides automatically. Trace data lives in a separate named Docker volume. Existing metrics and Lighthouse storage are unchanged.

## v0.36.0

### Lighthouse tracing uses OpenTelemetry

Framework execution boundaries now create standard OTel spans. Lighthouse builds inspect records from those spans and retains its bounded, richer debugging payloads. Existing inspect lookup IDs and `LIGHTHOUSE_INSPECT_*` retention settings remain supported; records add `otel_trace_id`, `span_id`, and `parent_span_id` for correlation.

After updating the CLI, review starter-kit ownership before running a full `forj render`, then rebuild the app. This refreshes framework-managed inspect, HTTP, and wiring code and synchronizes OTel dependencies. No minimum Go version change is required. Keep customized starter-kit source committed because a full render can refresh its scaffold.

Export remains off until configured outside the local Grafana default described above. Set `OTEL_TRACES_EXPORTER=otlp`, `OTEL_EXPORTER_OTLP_ENDPOINT`, and optionally `OTEL_SERVICE_NAME` to send traces independently from Lighthouse. HTTP/protobuf is the default; select gRPC with `OTEL_EXPORTER_OTLP_TRACES_PROTOCOL=grpc`. The generated `internal/inspects/README.md` lists supported settings, outbound HTTP instrumentation, application spans, and transport limits.

Malformed OTLP endpoint URLs, header names, or percent-encoding now fail construction without logging their values. App-owned exporter failures also use generic diagnostic messages while preserving the original cause through standard error unwrapping. Framework-generated exceptions export their type and a generic message; original error text stays in Lighthouse, alongside explicit application exception events. CLI span names use parsed command paths and argument placeholders, excluding flag and positional values. The instrumented HTTP client omits URL user information, query strings, and fragments from automatic span attributes, and uses generic failure descriptions without changing requests or caller-visible errors.

OTel head sampling now governs whether an execution is recorded, including inherited remote sampling decisions. Lighthouse's sample rate, capacity, and connection gate only reduce its local enrichment and retention. Nested `Begin` calls create independently finished child executions; retain the returned context and pair each call with `Finish`. Standard custom spans use normal OTel APIs.

This change adds HTTP propagation and tracing for existing runtime boundaries. Queue and event transports do not yet carry standard trace metadata across brokers. Prometheus metrics and existing logging contracts continue independently.

### Swagger terminology is now OpenAPI

The generated API reference uses Scalar to display OpenAPI documents. Framework labels, generated filenames, and canonical routes now use OpenAPI terminology.

After installing a CLI version that includes this change, run the targeted upgrade from your project root:

```sh
forj render --only openapi
```

This updates only the two generated OpenAPI files and the documentation route call in `internal/http/server.go`, then removes the old generated filenames. Dependencies, Wire output, environment files, and other framework code remain untouched. The command supports existing WebAPI and WebUI Apps, including named Apps. Unrecognized server wiring is reported before files change. Repeating the command is safe.

| Previous name | Canonical name |
| --- | --- |
| `internal/http/swagger.go` | `internal/http/openapi.go` |
| `internal/http/swagger_test.go` | `internal/http/openapi_test.go` |
| `/swagger` and `/swagger/` | `/openapi` and `/openapi/` |
| `/swagger/doc.json` | `/openapi/doc.json` |
| `API_SWAGGER_ENABLED` | `API_OPENAPI_ENABLED` |
| CLI resource ID `swagger` | CLI resource ID `openapi` |

Existing `/swagger` URLs remain working aliases. Settings resolve in this order: `API_OPENAPI_ENABLED`, `API_SWAGGER_ENABLED`, then `SWAGGER_ENABLED`. Existing disabled settings stay effective when the canonical setting is absent. There is no need to rename external deployment settings at the same time; use the canonical name for new configuration.

Update any scripts that select the CLI documentation resource by its old `swagger` ID to use `openapi`. The OpenAPI document artifacts remain at `build/openapi.json` and `build/<app>/openapi.json`.

Review the resulting diff and rebuild your App binaries using your normal build workflow. A full `forj render` includes this migration too, when a complete framework refresh is intended.

## Earlier beta project layouts

Projects created before the App composition layout should also review the [single-app structure migration guide](migration.md).
