Use the `orm` package imported by `internal/resources/database/orm.go`. If the App lacks this resource, enable its database component and render it first. Use GoForj migrations for schema changes.

| Project import | Check selected versions | Generator module |
| --- | --- | --- |
| `goforj.dev/orm` | `go list -m goforj.dev goforj.dev/orm` | `goforj.dev/orm/cmd/ormgen` |
| `goforj.dev/database/orm` | `go list -m goforj.dev goforj.dev/database` | `goforj.dev/database/cmd/ormgen` |

Use the same import for the model, its query methods and each service that takes `orm.DB`. Auth adapters can bring both modules into `go.mod`. The two packages define distinct Go types.

## Generate a model

For a posts table with an integer id and a required text title, run these commands from the Project root. Confirm the App and default database first. Apply pending migrations only to the intended development database.

```sh
forj migrate --dry-run
forj migrate
forj make:model posts --package blog --diff
forj make:model posts --package blog
```

Use the named App prefix when needed. SQLite generation requires a file-backed database. The maker runs the pinned ormgen CLI. Generate related tables in the same package so foreign keys can produce relationship loaders.

## Keep queries beside the model

Add reusable filters to `internal/blog/post.go`. Keep the struct, its scalar fields, JSON tags and business methods in that file. Preserve `TableName` and `//orm:columns`. After a schema change, edit the scalar fields and rerun the maker. Let ormgen maintain the marked relationship blocks and `queries_gen.go`. Commit both files.

```go
// Titled selects posts with the supplied title.
func (q PostQuery) Titled(title string) PostQuery {
    return q.Filter(Posts().Title.Eq(title))
}
```

With the database module or standalone ORM v0.4.1 or later, if only `*Code` implements both `sql.Scanner` and `driver.Valuer`, pass decoded keys to filters and `orm.Constraint.Value`. For example, if `Value` adds the prefix `stored-`, use `Code("a")` to match `stored-a`. In `Where` or a policy constraint, pass the plain string `"stored-a"` if you already encoded it. The ORM encodes `Code("stored-a")` as `"stored-stored-a"`, which can match a different row.

For PostgreSQL counts, keep typed Boolean filters such as `p.Published.Eq(flag)`. Check `internal/resources/database/connections_gen.go` for `goforj.dev/database/plugins/pgx` or `goforj.dev/orm/plugins/pgx`. With that adapter, PostgreSQL logs can show `TRUE` or `FALSE` for repeated counts. An ORM logger keeps values bound. Generated Projects with the Metrics component install one for database metrics and query traces. If the value must stay bound, use the session returned by `db.WithoutAutomaticStatementReuse()`. Leave the generated registration intact.

## Store a field as JSON, compressed data, or ciphertext

With the standalone ORM, native field storage needs ORM v0.7.0 or later and a framework maker that runs ormgen v0.5.0 or later. Refreshing Atlas alone does not update either dependency.

For a `labels` column stored as JSON or text, use `Labels []string` on `Post`. Import the Project's `orm` package and declare the rule in `internal/blog/post.go` outside the generated markers.

```go
// Fields stores labels as one JSON array.
func (p Post) Fields(f orm.Fields) {
    f.Field(p.Labels).JSON()
}
```

Run `forj make:model posts --package blog --diff`, review the changes, then rerun without `--diff`. Commit the model and `queries_gen.go` together. Test a typed update and read the stored value independently. A nil slice writes SQL NULL. An empty string slice writes `[]`.

For another format, use `.Codec(codec)` instead of `.JSON()`. The stock database resource supplies no compression or encryption providers. Pass application-owned, concurrency-safe providers declared at package scope, for example `f.Field(p.Body).Compress(compressor).Encrypt(cipher)` for a string or byte slice. Writes serialize first, then compress and encrypt. Reads reverse those steps. Use a binary column for bytes or variable-length text for base64. Keep fields used in keys, filters, and ordering separate.

Typed patches apply field rules but skip record hooks. Use full-record saves for rules that depend on another field. The maker flags `--encrypt` and `--compress` create hooks on new models. Never apply both a hook and a field rule to the same value. Before changing an existing format, verify old rows, defaults, NULLs, and empty values. Plan a data migration if the formats differ.

## Declare relationships without foreign keys

The maker infers supported relationships from database foreign keys within the model package. A field named `DepartmentID` alone does not declare a relationship. When the schema omits constraints, declare the links in Go. This does not enforce referential integrity in the database.

For example, generate `Ticket`, `Department` and `Entry` in the same package, `internal/support`. Import the Project's `orm` package and add this method beside `TableName` in `ticket.go`. Keep it outside the generated relationship block.

```go
// Relationships links tickets to their department and entries without foreign keys.
func (t Ticket) Relationships(r orm.Relations) {
    r.BelongsTo(Department{}, t.DepartmentID)
    r.HasMany(Entry{}.TicketID)
}
```

`BelongsTo` uses the ticket's department ID to load its department. `HasMany` finds entries whose ticket ID matches the ticket's primary key. Declare only the links that the maker cannot infer.

Run `forj make:model tickets --package support` again. The maker maintains the `Department` and `Entries` fields between the relationship markers and writes the loaders to `queries_gen.go`. Use the generated methods to load both relationships.

```go
ticket, err := db.Query[Ticket]().
    WithDepartment().
    WithEntries().
    ByID(ctx, id)
```

## Format queries by stage

Put each stage of a multi-stage query on its own line. Leave the dot at the end of the preceding line. When a filter combines predicates, put each predicate on its own line with a trailing comma.

### Preferred

This delivery queue uses an integer sent flag. The query selects up to 100 unsent deliveries due for retry.

```go
rows, err := s.db.Query[Delivery]().
    Filter(
        Deliveries().Sent.Eq(0),
        Deliveries().RetryAt.Lte(now),
    ).
    Limit(100).
    All(ctx)
```

### Short lookup

Keep a direct lookup on one line.

```go
ticket, err := s.db.Query[Ticket]().ByID(ctx, id)
```

### Avoid dense chains

Avoid packing the filter, limit and read into one line. Running `gofmt` leaves this expression intact.

```go
rows, err := s.db.Query[Delivery]().Filter(Deliveries().Sent.Eq(0), Deliveries().RetryAt.Lte(now)).Limit(100).All(ctx)
```

## Choose a report shape

Use typed filters and `Report[Row]()` for projections and aggregates. When several expressions use the same model, give its selector a short local name. Use a different name for each side of a join. Keep a single column reference inline.

```go
type Summary struct {
    DepartmentID int64
    Count        int64
}

rows, err := db.Query[Ticket]().
    Report[Summary]().
    GroupBy(Tickets().DepartmentID).
    Count().
    All(ctx)
```

## Generate typed methods from SQL

Use the fluent builder for composable filters. For handwritten SQL, install sqlc v1.32.0 on your PATH. Apply migrations to the App's default development database before generating queries.

Check `forj --version` and the Project's selected module versions before regenerating. The CLI selects ormgen for `forj dev`. The App compiles `make:model` from its `goforj.dev` dependency. Upgrade both together so the maker recognizes files marked `model SQL v2`.

With the database generator or standalone ormgen v0.7.0, save the query below in `posts.sql` or `post.sql` beside `post.go`. Choose one filename per model. For the posts table above, this generates a method on `PostQuery` that returns the same model as a typed read.

```sql
-- name: Listed :many
SELECT id, title FROM posts ORDER BY id;
```

```go
posts, err := db.Query[Post]().Listed().All(ctx)
```

Finish a model `SELECT` with `.All(ctx)` for `:many` or `.First(ctx)` for `:one`. Writes, statements beginning with `WITH` and standalone reports take `ctx` first. For apps generated with ormgen v0.6.1, use `post.sql` and `Listed(ctx)` until you regenerate. Use standalone ORM v0.14.1 or newer for joined models with nullable scanner fields.

For a standalone report, put the SQL in its own file. This example in `internal/reports/activity.sql` counts entries per ticket.

```sql
-- orm:queries

-- name: ByTicket :many
SELECT ticket_id, COUNT(*) AS entry_count
FROM entries
GROUP BY ticket_id
ORDER BY ticket_id;
```

Run `forj dev` with a managed database App. Saving the SQL triggers the normal generation phase. GoForj caches the pinned ormgen executable across runs. On startup, ormgen checks the schema and writes `queries_gen.go` before compilation. During development, unrelated Go edits skip SQL generation. If you change the schema outside the Project, restart `forj dev` to recheck every query.

Call the generated method on the current session.

```go
rows, err := db.Query[reports.Activity]().ByTicket(ctx)
```

Keep tenant and soft-delete predicates in the SQL. Start with a fresh query. Commit the SQL and generated Go files together. Ordinary builds use the committed bindings. For manual generation, set `ORM_DATABASE` to the migrated database and run `ormgen sync -native -driver sqlite -dir internal/reports` with the matching driver. Use `-check` in CI.

## Run inline SQL

Use `RawAs` to read a one-off window function or custom join into a slice of structs. The standalone ORM requires v0.5.0 or later. This SQLite example returns the latest entry ID for each ticket in one department.

```go
type Latest struct {
    TicketID int64
    EntryID  int64
}

const query = `SELECT e.ticket_id, MAX(e.id) AS entry_id
FROM entries e
JOIN tickets t ON t.id = e.ticket_id
WHERE t.department_id = ?
GROUP BY e.ticket_id`

rows, err := db.RawAs[Latest](ctx, query, departmentID)
```

Bind values separately. Use `$1` for PostgreSQL. Give each column a unique label that matches one exported field, ignoring case and underscores. Use pointers or `sql.Null[T]` for nullable values. Test empty results and rows outside the requested scope.

Use `tx.RawAs` inside a transaction. For streaming or older runtimes with callback support, use `Raw`. Both require an unscoped writer and reject policies, table routing, resolvers and shard sessions. Keep tenant predicates explicit in SQL. Keep scoped queries on the typed API.

From ORM v0.6.0, ordinary `Raw` and `RawAs` calls reuse the active transaction. Return query and scan errors from the transaction callback. To continue after a failure, use a nested `tx.Transaction` and return the error from the inner callback so the ORM rolls back to its savepoint. With `BindTx`, the caller owns rollback.

## Inject the session once

In the blog package, import `context` and the Project's `orm` package. Register `blog.NewService` once in the owning App's `wire/inject_services_app.go`. The database resource provides `orm.DB` through `database.NewORM`. There is no per-model Wire registration.

```go
// Service shares the App's database session across publishing operations.
type Service struct {
    db orm.DB
}

// NewService receives the App's default session.
func NewService(db orm.DB) *Service {
    return &Service{db: db}
}

// ByTitle lists matching posts with the newest IDs first.
func (s *Service) ByTitle(ctx context.Context, title string) ([]Post, error) {
    return s.db.Query[Post]().
        Titled(title).
        Sort(Posts().ID.Desc()).
        All(ctx)
}

// PublishPair keeps both posts in the same transaction.
func (s *Service) PublishPair(ctx context.Context, first, second *Post) error {
    return s.db.Transaction(ctx, func(tx orm.DB) error {
        if err := tx.Query[Post]().Insert(ctx, first); err != nil {
            return err
        }
        return tx.Query[Post]().Insert(ctx, second)
    })
}
```

Run one operation at a time on each transaction. Pass the innermost callback session into helpers, including inside hooks. The caller's context alone does not select the transaction. Resume using the parent after the nested callback returns. If ORM v0.4.1 or later returns `orm.ErrTxBusy`, check for a captured parent or parallel queries on the same transaction.

For named connections, inject `*database.Connections` and resolve `connections.Connection("analytics")` before starting the transaction. Keep the pool lifecycle with the App.

Use `ByID(ctx, id)` for a single key and check `errors.Is(err, sql.ErrNoRows)` for missing records. Use generated loaders such as `WithUser()` only when present. Check public response fields before returning a model as JSON.

Run `forj build` and `go test ./...`. Verify a failed second write rolls back the first and leaves unrelated rows unchanged. Rerun the maker and check that the model methods and bindings are stable.
