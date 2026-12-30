# Move an existing Project from GORM to GoForj ORM

Use this guide when the target renderer supplies `database.NewORM` and generates `queries_gen.go` with `forj make:model`. The database API changes across the Project. Upgrade all Apps that share the database resource together. Keep the previous binary and a tested rollback path until both versions can read the same stored data.

## Inventory the current behavior

Start with the target CLI's `forj render --plan --json` in a disposable Project copy. Compare the previous and target scaffolds. Record which files contain App changes. Keep production credentials and data out of the copy.

```sh
git grep -nE 'gorm[.]io|gorm:"|sqlite/gorm|gormbridge|[.]AutoMigrate|[.]Builder[(]|[.]For[(]|New[A-Za-z]+Repo|[.]Transaction[(]' -- '*.go'
git ls-files '*go.mod' '*.db-relationships.yaml' '*queries_gen.go' '*inject_repositories_app.go'
```

Include each App's Wire inputs, controllers, jobs, commands, auth, OAuth, test fixtures and named connections. Record custom scopes, hooks, preload paths, cache invalidation, timezone settings and transaction boundaries. Capture representative JSON responses and database reads with synthetic data before editing.

## Rebuild the scaffold in isolation

1. In a clean reference Project with the same components and target version, render the database resource, auth and Wire files. Compare `internal/resources/database`, `app/make_commands.go`, both Wire graphs, migrations and test helpers. Remove the stock `gorm_log_writer.go` when adopting the new resource. Port any custom logging or metrics explicitly.
2. Keep the existing GoForj migration files, timestamps, streams and history rows. The migration runner now accepts the SQL handle and dialect from `connections.SQL(name)`. Custom runners call `migrate.Run(ctx, pool, dialect, changes, options)`. Moving data access alone requires no table rebuild, history reset or new migration. If the App used AutoMigrate, capture that schema in reviewed GoForj migrations before removing it.
3. Use an isolated database with the same driver and schema. Check the selected App and default connection before running `forj migrate --dry-run` and `forj migrate`. Use the named App prefix for additional Apps. The model maker reads the default connection. For a different target, select it as the default in the disposable copy. SQLite needs a file-backed database.
4. Generate related models together in a clean package. If old types prevent the App from compiling, generate in the reference Project first. Never delete customized files to make a generator run.

```sh
forj make:model users --package blog
forj make:model posts --package blog --diff
forj make:model posts --package blog
```

The first run scaffolds scalar fields. On subsequent runs, maintain scalar fields in the Go struct and regenerate mappings. Keep `TableName`, the `//orm:columns` directive and any explicit column mappings. Preserve application methods outside the marked relationship block. Commit `queries_gen.go` with its model files. The pinned ormgen tool may need a module download on first use.

Check each old relationship against actual foreign keys and the generated loaders. The new maker does not read `.db-relationships.yaml`. Port custom joins, polymorphic relations and ambiguous keys explicitly. Keep the old configuration until tests prove that each lookup still works.

## Update App-owned wiring

Update the Project's `goforj.dev` requirement to the target release before running App commands. Match the target render's ORM and driver versions in each affected module. New database Projects select `goforj.dev/orm` v0.7.0 and use `goforj.dev/orm/cmd/ormgen` v0.5.0. The maker runs the pinned CLI itself.

| App-owned code | Change |
| --- | --- |
| `makecmd.NewModelCmd(db.DefaultSQL)` | Pass `db.ORMSource`. Custom sources return the dialect, DSN or SQLite file path, and error. Keep connection details out of logs. |
| `make:model --config` or `ModelCmd.Config` | Remove the option and migrate the relationship definitions. Replace extensions built on the former maker's field and relationship metadata with Go model declarations and query methods. |
| Production and HTTP test Wire sets | Include `database.NewORM` in both. Keep the isolated test connections. Register shared services in the owning App's `wire/inject_services_app.go`. |
| `connections.For(ctx).Default()` | Inject `orm.DB` for ordinary work. Replace `connections.Transaction` with the selected session's `Transaction`. Pass its callback session explicitly. |
| Auth Wire providers | Remove stock auth repository constructors. Match the target `auth.NewService` inputs, including the session, cache and enabled providers. Check both OAuth-enabled and local sign-in paths when applicable. |

## Replace repository calls

Inject `orm.DB` from `goforj.dev/orm` into the service and register the service constructor once. Remove unused repository constructors from Wire inputs after replacing their callers. Preserve any domain interface that enforces policy or represents a useful test boundary.

```go
// Published restricts the author's feed to visible posts.
func (q PostQuery) Published() PostQuery {
    return q.Filter(Posts().Published.Eq(true))
}
```

```go
posts, err := s.db.Query[blog.Post]().
    Published().
    Filter(blog.Posts().UserID.Eq(userID)).
    WithUser().
    Sort(blog.Posts().ID.Desc()).
    All(ctx)
```

| Previous behavior | Native equivalent or review |
| --- | --- |
| Repository lookup by ID | `db.Query[Post]().ByID(ctx, id)` returns a value. Match the declared key type. Check `errors.Is(err, sql.ErrNoRows)`. |
| Create | `db.Query[Post]().Insert(ctx, &post)`. Check generated IDs, defaults and timestamps. |
| Save or update | Use `Save(ctx, &post)` for a full record with the intended identity. For a partial update use `UpdateOne` or an explicit filtered update. Test missing rows, zero values and any previous upsert fallback. |
| Preload | Use generated methods such as `WithUser()`. Check whether the relationship is a pointer, a slice or absent. |
| Soft deletion, tenant scopes and callbacks | Recreate visibility and ownership rules explicitly. Check affected row counts and untouched records. |
| Named connection | Inject `*database.Connections` when needed. Resolve `db, err := connections.Connection("analytics")`. Keep each transaction on its selected session. |
| Direct SQL | Use `connections.SQL(name)` for a pool and dialect, or `DefaultSQL()`. The registry owns the pool. Pool calls do not join a transaction. |

Run queries one at a time and pass the innermost callback session through every participating helper. Passing the callback's context alone no longer selects the active transaction.

```go
return s.db.Transaction(ctx, func(tx orm.DB) error {
    if err := tx.Query[blog.Post]().Insert(ctx, &post); err != nil {
        return err
    }
    return s.recordPublication(ctx, tx, post.ID)
})
```

## Check observability

With `DB_QUERY_LOGGING=true`, the native logger writes to standard error. When database instrumentation is active, GoForj uses structured statement logs to preserve SQL fingerprints, slow query metrics and inspection events. Check log parsers and alerts, including missing-row handling. Pool calls and the migration runner bypass ORM logging. Do not log sensitive values in SQL literals.

## Protect stored values and public responses

Compare the old and new field types, column names, key widths, null handling, boolean defaults, decimal precision and timestamp behavior. Keep JSON tags or use response types, especially for secrets and relationship fields. Preserve the distinction between NULL and an empty value.

Review each GORM `Save` call. With an explicit key, native `Save` updates an existing row and returns `sql.ErrNoRows` when it is missing. Use an explicit insert or upsert when creation is intentional. Test a missing key and verify unrelated rows remain unchanged.

Use `Report[Row]()` for typed projections. For custom SQL on an unscoped writer, v0.5.0 adds `db.RawAs[Row](ctx, query, args...)`. Match result aliases to exported fields and pass values separately. Use the callback's `tx.RawAs` for transactional reads. Preserve tenant predicates. Both `Raw` and `RawAs` reject policies, table routing, resolvers and shard sessions.

With ORM v0.6.0 or later, return `Raw` and `RawAs` errors from the transaction callback. If the caller needs to continue after a failure, [use an explicit savepoint](../../UPGRADING.md#review-raw-sql-in-transactions).

For a column that always stores JSON, compressed data, or ciphertext, consider a [field rule](https://github.com/goforj/orm/blob/v0.7.0/README.md#compress-and-encrypt-fields) instead of a record hook. Declare `Fields(f orm.Fields)` on the model and regenerate the package. Supply compatible providers for compression and encryption. Typed updates use the field rule. Remove any hook that applies the same transformation before enabling it.

Translate custom GORM hooks that depend on the whole record to native callbacks with the signature `BeforeSave(context.Context, orm.DB) error` or `AfterFind(context.Context, orm.DB) error` as appropriate. Review each write path separately. Bulk operations and partial changes can bypass complete-record hooks. For encrypted or compressed fields, keep historical keys and formats. Verify a previously encoded fixture can be read, then save twice and independently inspect the stored bytes. Stop if values are written in plaintext, double encoded or unreadable by the rollback binary.

Compare auth and OAuth models with the new scaffold. Port custom fields and providers before replacing them. Exercise password verification, disabled users, lockouts, login sessions, expiry, revocation, password resets, verification tokens and OAuth state reuse. Verify that API responses omit password hashes, token digests and secrets.

## Verify the upgrade

Run these checks for each affected module and App. Apply the target renderer again in the disposable copy and check the diff for unexpected changes.

```sh
forj generate --db
forj build
go mod tidy
go test ./...
go vet ./...
go list -deps -test ./... | grep -E '^(gorm[.]io/|goforj[.]dev/(sqlite/gorm|orm/plugins/gormbridge))'
```

Confirm `go list` succeeds and the filter prints no matches. Inspect `go mod why gorm.io/gorm` if a match remains. The SQLite driver module at v1.0.0 also publishes an optional GORM adapter. Its module metadata can list GORM even when the App imports no GORM packages. Check the built binary with `go version -m`. Run driver-specific tests for successful commits, a failed second write, cancellation, unaffected rows and named database isolation. Compare query logs, metrics and key workflows with the baseline. Report any untested backend, unresolved custom code or rollout dependency before recommending deployment.
