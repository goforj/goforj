# Generated App Extension Points

This document explains where users and agents should add custom app behavior in rendered apps.

## Lifecycle Hooks

Primary extension point:

- `app/lifecycle.go`

Use this when adding:

- startup hooks
- shutdown hooks
- custom app runtime wiring

## Native ORM models

For a new package, apply the migration to the App's default database and preview the model.

```sh
forj make:model posts --package blog --native --diff
forj make:model posts --package blog --native
```

The maker runs the pinned ormgen CLI. Its first run may download Go modules. SQLite requires a file-backed database. Generate related tables in the same package so ormgen can follow foreign keys.

Keep domain methods and reusable query filters beside the struct in `internal/blog/post.go`. For a table with a boolean `published` column, add this method.

```go
// Published selects posts visible to readers.
func (q PostQuery) Published() PostQuery {
    return q.Filter(Posts().Published.Eq(true))
}
```

Inject `orm.DB` from `goforj.dev/orm` into the service. Run `forj build` after changing the constructor. The same dependency serves every model.

```go
posts, err := s.db.Query[blog.Post]().Published().All(ctx)
```

Use the callback session for every operation inside `s.db.Transaction`. For an existing GoForj `Connections.Transaction`, call `connections.For(ctx).ORM("default")` with the callback context. The injected session rejects queries with that context to prevent writes outside the transaction. Use the scoped adapter for named connections and raw SQL. The App owns the pool and closes it at shutdown.

Rerun the same maker command to refresh `queries_gen.go` and the marked relationship fields. The initial scaffold derives scalar fields from the table. Maintain those fields yourself as the schema changes. Review JSON tags before exposing a model through an API.

Keep GORM models in separate packages and continue using the maker without `--native` for them. Native queries bypass GORM callbacks, logging and scopes. Models that depend on encryption or compression hooks require the GORM path.

## Routes

Use the app’s route registration surfaces and generated controller wiring.

If a route registration pattern should change for all apps, fix the template/framework source rather than only the rendered app.

### Create JSON endpoints

Declare writable fields beside the controller method with `goforj.dev/validation/input`. Select fields on the model that `make:model` generated.

```go
var createPost = input.Define(func(p *Post, r *input.Rules) {
	r.Field(&p.Title).NotBlank()
	r.Field(&p.Body).NotBlank()
})
```

Call `post, err := web.BindValid(ctx, createPost)` and return binding errors from the handler. Set server-owned values on the resulting post and pass it directly to `repo.Create(ctx.Context(), post)`. Each request gets a fresh model. Use a presence-aware update input when a partial update must distinguish omitted fields from explicit zero values.

## Commands

Custom commands belong in the generated command surfaces, not ad hoc shell wrappers around the app.

If the command shape itself should exist for all apps, fix the template source.

## Schedules

Primary schedule extension point:

- `app/schedules.go`

Rules:

- keep the registry declarative and app-owned
- give schedules stable explicit names
- prefer direct calls into owning domain types instead of thin scheduler-owned wrapper methods

Good pattern:

- `s.Every(30).Seconds().Name("monitor:poll").Do(s.InspectTask("monitor:poll", r.monitorCheckJob.RunScheduledPoll))`

Avoid:

- accumulating many `runX` helper methods on `Scheduler`
- important anonymous callbacks that produce poor operator/debug visibility

## Lighthouse / Operator Glue

The framework owns operator commands and their response formats. For example, `lighthouse/scheduleview` translates the App scheduler into console commands and schedule metadata. Generated Wire providers pass the scheduler, route list and configured resource managers to the corresponding framework capabilities.

## Storage

Generated apps now have a richer storage surface than just a single default disk.

Important rules:

- default disk is required
- named disks are optional and may degrade independently
- Lighthouse storage behavior depends on the generated storage manager and discovery wiring

If a storage capability should exist across apps, the fix usually belongs in one of:

- `internal/generate/storages.go`
- `templates/internal/runtime/discovery.go.tmpl`
- the framework storage browser in `lighthouse/storageview/` and storage benchmark in `lighthouse/benchmark/storagebench/`

Do not patch only the rendered app if the intent is to change how disks are discovered, labeled, degraded, or surfaced in Lighthouse for all apps.

Common generated files worth inspecting during storage issues:

- `internal/resources/storages/manager_gen.go`
- `internal/runtime/discovery.go`

## Environment Policy

Project-specific env values live in the rendered app.

Framework-wide env conventions belong in GoForj templates and runtime code.

The generated environment contract has distinct ownership boundaries:

- `.env` is private local state
- `.env.example` is a safe committed inventory
- `.env.testing` is a safe committed test profile

Generation synchronizes the committed contracts from local state while blanking secret-like framework values and every newly discovered application value. A developer must explicitly place a safe application default in `.env.example` before generation propagates it to `.env.testing`; existing committed application values remain authoritative. Extensions should not create a competing `.env.test` convention. Use process environment variables for CI-only or live integration credentials because they override `goforj/env` file values, and run a repository secret scanner in addition to reviewing contract diffs.

Recent practical lesson:

- `.env` changes during `forj dev` are a supervisor/watcher concern, not just an app runtime concern
- if the bug is about stale env in build/run watchers, the fix belongs in `forj dev`, not in the generated app

## User Code vs Framework Code

A good rule:

- app-specific business behavior belongs in the rendered app
- framework/runtime shape belongs in GoForj source

If rerender should preserve the behavior, the real fix likely belongs in GoForj.

Applied to recent scheduler work:

- scheduler admin/introspection primitives belong in `scheduler/v2` when they are UI-agnostic
- Lighthouse command wiring and UI payload shaping still belong in the generated app
