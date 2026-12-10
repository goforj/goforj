# Port SQL migrations to Go

The target App compiles its migrations into the binary. Port the Project's SQL files in a disposable checkout before the first full render. Keep the baseline revision available for comparison. Search App code for `RegisterMigration`, `GetMigrationSQL`, and custom migration commands. Include Go-registered changes in the inventory and port tests that read embedded SQL to exercise the converted methods on the same fixtures. Follow the [maker upgrade instructions](../../UPGRADING.md#built-in-make-commands) for App-owned callers of the old local maker.

Back up each deployed database before conversion. For portable backups, keep the baseline Project revision and its CLI together with the archive. The portable restore checks a fingerprint of migration names. Converting driver-specific SQL files to one Go file, or including migrations from additional streams, can change that fingerprint. To recover a pre-upgrade archive, use the baseline checkout and CLI to restore it into a database with the baseline schema, then run the upgrade checks below against that database.

## Inventory the existing migrations

From the Project root, list both directions, including files under named Apps and connections.

```sh
rg --files --hidden --no-ignore migrations -g '*.up.sql' -g '*.down.sql' | sort
```

Group the files by **App, connection, and history name**. Within each group, identify the generic pair and each driver-specific pair. The old runner selected a matching driver pair in preference to the generic pair. Preserve that choice separately for each engine the Project supports. Record which names were absent on each engine. Include seed data, backfills, triggers, and custom edits to stock migrations.

Record applied names from the `migrations` table on a restored copy of each deployed database. Use the baseline CLI to capture the pending list for each stream. A fresh database has no applied history. Flag unmatched directions, driver-only migrations without an equivalent on another configured engine, and names that would collide on a shared database. The history table requires a unique name across that database. The target stops when a name belongs to another stream or an applied name is missing from its catalog. Resolve those cases with the App owner before retiring the SQL.

## Translate each pair into its App and connection

Write one `package migrations` Go file per history name under `migrations/<app>/<connection>/`. For SQL files directly under `migrations/`, use `migrations/app/default/`. For files in a single-App connection directory such as `migrations/analytics/`, use `migrations/app/analytics/`. Keep existing App and connection directories such as `migrations/billing/ledger/`.

Two directory names need special handling under Go's import rules. For an App named `vendor`, use `migrations/vendor.migrations/<connection>/`. For a connection named `internal`, use `migrations/<app>/internal.migrations/`. The maker creates these directories automatically. Keep the original names in configuration and commands, for example `--connection internal`.

Put package helpers, tests, and files referenced by `//go:embed` alongside the migrations that use them. Keep the generated command adapters and catalog at the root of `migrations/`. Include `func init() { Migrations.Add(YourType{}) }` directly in each timestamped migration file. Register the type whose `Up` is declared in that file, including when the type uses pointer receivers. Keep build tags and cgo imports in helper files so every App binary includes the same migration history. Run `forj render` to check the ported sources. The first render creates a package-level `Migrations` set and imports the package in the Project catalog. Each subsequent build picks up files added to that stream. The compiled App derives each history name from its source filename and sorts pending names within the selected stream. Rollback follows the order recorded in the database.

Keep the timestamp and slug exactly as recorded. For example, `migrations/billing/ledger/2026_01_01_000000_prioritize_invoices.postgres.up.sql` contributes to `migrations/billing/ledger/2026_01_01_000000_prioritize_invoices.go`. The maker assigns a new timestamp, so create the file under its existing name when porting history. If the name ends in a Go build suffix such as `_windows`, use `_windows_.go` to preserve its identity. If a historical name cannot be represented, document the name mapping and agree on a history update with the owner before deployment.

Suppose the existing forward migration adds a priority column and backfills invoices. Its rollback drops that column.

```sql
-- Up
ALTER TABLE invoices ADD COLUMN priority INTEGER NOT NULL DEFAULT 0;
UPDATE invoices SET priority = 1 WHERE amount_cents >= 10000;

-- Down
ALTER TABLE invoices DROP COLUMN priority;
```

The complete Go file preserves the default, backfill condition, statement order, and rollback.

```go
package migrations

import "github.com/goforj/goforj/schema"

// init includes this migration in the ledger stream.
func init() { Migrations.Add(PrioritizeInvoices{}) }

// PrioritizeInvoices records priority for invoices that meet the amount threshold.
type PrioritizeInvoices struct{}

// Up assigns priority to existing qualifying invoices and defaults new invoices to zero.
func (PrioritizeInvoices) Up(s *schema.Editor) {
	s.AddColumn("invoices", schema.Integer("priority").Default(0))
	s.SQL("UPDATE invoices SET priority = 1 WHERE amount_cents >= 10000")
}

// Down removes the priority column added by Up.
func (PrioritizeInvoices) Down(s *schema.Editor) {
	s.DropColumn("invoices", "priority")
}
```

Read each historical statement in order. A current model shows the final schema and can omit earlier backfills, renames, and constraints.

| Original DDL | Translation to check |
| --- | --- |
| Generated integer primary key | Use `schema.ID("id")` when its width and generation behavior match. An application-assigned key needs its original type with `.PrimaryKey()`. |
| Nullable column or literal default | Columns default to `NOT NULL`. Add `.Nullable()` for nullable columns and preserve the original default separately. |
| Foreign key | Match the parent key's type and preserve its delete and update actions. `schema.ForeignID("user_id")` selects a type. `.References("users", "id")` adds the constraint when creating the table. |
| Named foreign key or CHECK on an existing table | On PostgreSQL, MySQL, and MariaDB use `s.AddForeignKey`, `s.AddCheck`, and `s.DropConstraint`. Keep composite key columns in their original order. On SQLite, preserve the table rebuild. |
| Named index | Use `s.Index` or `s.UniqueIndex` with the original name and column order. Preserve predicates, expressions, or sort directions in SQL. |

Share equivalent operations across engines. For example, put a common named index in one `s.Index` call after any driver-specific column definitions. Keep exact DDL in `s.SQL` when an editor operation changes its meaning, such as a decimal precision, a partial index predicate, or a generated column expression. Pass one complete driver statement per call. Read statement boundaries from the original SQL. A semicolon can occur in a comment, a quoted value, a trigger, or a function body. A mechanical split can turn comment text into executable SQL. If the old runner mishandled a statement, reproduce the failure on a disposable database and record the intended correction and its effect. Omit client directives such as `DELIMITER`.

The runner manages transactions on PostgreSQL and SQLite. Remove standalone transaction wrappers such as `BEGIN` and `COMMIT` when porting SQL. Keep trigger and function bodies intact.

For a PostgreSQL migration that builds an index while the table remains writable, add `.Concurrently()` to `Index` or `UniqueIndex`. Use the same modifier on `DropIndex` for a concurrent drop. The index must be the only operation in that direction.

```go
// Up indexes invoices for account lookups while new invoices are written.
func (IndexInvoicesByAccount) Up(s *schema.Editor) {
	s.Index("invoices", "idx_invoices_account", "account_id").Concurrently()
}

// Down removes the account index while invoices are still being written.
func (IndexInvoicesByAccount) Down(s *schema.Editor) {
	s.DropIndex("invoices", "idx_invoices_account").Concurrently()
}
```

The runner holds its migration lock while PostgreSQL changes the index outside a transaction, then writes history. If the process stops between those steps, rerun the same command. A valid index with the requested definition, or an already completed drop, lets the runner finish the history write. An invalid or conflicting index stops the migration for inspection. For Projects supporting other drivers, select their regular index operation in a dialect branch. Other PostgreSQL statements that require execution outside a transaction still need a separate deployment step.

When porting a PostgreSQL `NOT VALID` foreign key or `CHECK`, call `.NotValid()` on the constraint. PostgreSQL enforces it on new writes immediately. Keep the historical validation in its own migration, for example:

```go
// Up checks historical invoices after the backfill has corrected their amounts.
func (ValidateInvoiceAmounts) Up(s *schema.Editor) {
	s.ValidateConstraint("invoices", "check_invoice_amount")
}

// Down restores enforcement for new writes with historical validation pending.
func (ValidateInvoiceAmounts) Down(s *schema.Editor) {
	s.DropConstraint("invoices", "check_invoice_amount")
	s.AddCheck("invoices", "check_invoice_amount", "amount_cents >= 0").NotValid()
}
```

The earlier migration adds `check_invoice_amount` with that same `AddCheck(...).NotValid()` call. In a multi-database Project, retain the engine scope of the original migrations.

Where the effective SQL differs, branch on `s.Dialect()` inside the affected method. The editor reports `sqlite` for SQLite, `postgres` for PostgreSQL, and `mysql` for both MySQL and MariaDB. Verify a shared branch on both servers if the Project supports both. Flag SQL that needs separate MySQL and MariaDB behavior or a different transaction mode. Preserve the original rollback order and data effects. Record any documented irreversible cleanup and what restoring its data would require. Ask the owner about a missing or ambiguous rollback.

Two historical cases have different effects on the migrations table.

- A direction containing only an intentional no-op still participates in history. Call `s.Noop()` as its sole operation and keep the original reason in a comment. An empty method is an error. For a one-way data cleanup, rolling back its history entry leaves the cleaned data as it is.
- A migration that never existed on an engine must stay out of that engine's history. Implement `AppliesTo` on the migration type to select its engines for both directions. For example, this historical migration shipped only for SQLite and the MySQL driver.

```go
// AppliesTo preserves the two driver variants shipped by this migration.
func (PrioritizeInvoices) AppliesTo(dialect string) bool {
    return dialect == "sqlite" || dialect == "mysql"
}
```

When checking temporal columns, MySQL `DATETIME` and `TIMESTAMP` differ in range and time zone handling. Use `schema.DateTime` to preserve a calendar date and time without a time zone. Check automatic update expressions separately.

## Review the converted source

Treat a mechanical SQL-to-Go wrapper as an intermediate draft. Before accepting the port, inspect every `s.Dialect()` switch and `s.SQL` call. Collapse branches with equivalent behavior, including identical no-ops, then express each supported operation with the editor. Preserve the clauses that require raw SQL. For large histories, group repeated SQL shapes and review a representative of each shape against the editor and the old database. Record the reason for each remaining category of raw DDL, such as conditional drops, generated columns, or a table rebuild. Keep SQL readable with multiline literals where appropriate.

For example, suppose MySQL appends a `LONGTEXT` column at a specific position, while PostgreSQL and SQLite add a text column with a literal default. One branch preserves the MySQL clause. The other two engines share the typed change.

```go
// Up retains the MySQL storage type and column position.
func (AddProfileData) Up(s *schema.Editor) {
    if s.Dialect() == "mysql" {
        s.SQL("ALTER TABLE profiles ADD COLUMN payload LONGTEXT NOT NULL AFTER avatar")
        return
    }
    s.AddColumn("profiles", schema.Text("payload").Default(""))
}

// Down removes the payload column on each supported engine.
func (AddProfileData) Down(s *schema.Editor) {
    s.DropColumn("profiles", "payload")
}
```

This example assumes the historical rollback simply dropped the column on each engine. A SQLite rollback that rebuilt a table and copied its rows needs its own branch and a populated fixture.

## Verify before retiring the SQL

1. Run `forj render` with the target CLI in the disposable checkout. Check that `migrations/migration_catalog_gen.go` imports each App/connection package. For every history name in the inventory, check its filename in that package and the call to `Migrations.Add` in that file. Check that customizations survived the render. Build the affected Apps and run the Project's tests.
2. For each supported engine, apply the old migrations and the converted migrations to separate fresh databases with the same starting data. Compare columns, defaults, constraints, indexes, and affected rows. For the example, check invoices below and at the threshold, then insert a new invoice and check its default. On disposable databases, roll back and reapply the converted chain. Exercise populated rollback constraints with rows that should pass and rows that should make the rollback fail. Verify that a refusal preserves the affected rows.
   Check any database image change in the render diff separately. First validate the migration format on the deployed engine version, then rehearse the intended server upgrade on a disposable restore.
3. On a restored database, point the target App at the same stream used for the baseline preview. Run `forj migrate --dry-run --connection default` for the default App, or, for the example above, `forj billing migrate --dry-run --connection ledger`. The pending names should match the baseline. Previously applied names must stay out of the preview. Also test a baseline database one migration behind. Check that the converted runner applies exactly the remaining name and preserves the previous history rows and application data.
4. Remove the converted SQL files after those checks pass. Commit their replacements, the generated stream declarations, and the Project catalog together. Record the streams and engines tested and any cases that still need verification. Take a new backup of each deployed database after the upgrade and verify that it restores into a disposable database.

## SQLite foreign keys

New database-backed Projects seed `DB_SQLITE_FOREIGN_KEYS=true` in their environment. Existing environments retain their setting. Before enabling enforcement on an existing SQLite database, run `PRAGMA foreign_key_check` and repair any rows it reports. Set `DB_SQLITE_FOREIGN_KEYS=true` and restart the App so every pooled connection opens with enforcement enabled. A custom `DB_DSN` controls its own pragmas. Include `_pragma=foreign_keys(1)` in that DSN when you need enforcement.

When porting a SQLite parent-table rebuild, keep `s.SQL("PRAGMA foreign_keys = OFF")` as the first statement and `s.SQL("PRAGMA foreign_keys = ON")` as the last statement in each direction that needs them. Between them, create the replacement table, copy the rows, replace the old table, and recreate any affected indexes or triggers. The runner switches enforcement on the same connection before taking the write lock, checks foreign keys before commit, and restores the connection setting afterward. A failed rebuild rolls back its data and history together. A change in enforcement mode starts a separate transaction, so earlier groups may already have committed.

Test both directions with rows in a child table that uses `ON DELETE CASCADE`. Check that the same children still reference the same parents. A database with all its children deleted can pass `PRAGMA foreign_key_check`.

## Interrupted MySQL or MariaDB migrations

These engines can commit DDL before the history write. An interrupted attempt leaves its name and direction in `migration_attempts` and blocks further applies and rollbacks on that database. Inspect the reported statement number, the actual schema, and the `migrations` row. Restore the schema and data to their state before the attempt, or complete the intended change and reconcile its history row. Remove the matching attempt row only after verifying that schema and history agree. Run a preview before resuming.
