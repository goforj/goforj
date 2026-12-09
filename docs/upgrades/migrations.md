# Adopt Go migrations

Database-backed Apps compile migrations into the binary. Each App-owned Go type implements `Up(*schema.Editor)` and `Down(*schema.Editor)`. The framework supplies the editor, runner and `make:migration` command.

1. Back up each deployed database and record its applied names from the `migrations` table. Review customizations to the App's migration commands, registration and maker before rerendering. Port custom behavior and tests. Follow the [maker upgrade instructions](../../UPGRADING.md) for App-owned callers of the old local maker.
2. For each migration, combine its forward, rollback and dialect files into one Go source in the same App and connection. For example, `2026_01_01_000000_add_status.up.sql` and its rollback become `2026_01_01_000000_add_status.go`. Preserve the timestamp and slug so previously applied entries keep their history. For names ending in a Go build suffix such as `_windows`, add an underscore before `.go` to preserve the recorded name across platforms. If a hand-named migration needs a new timestamped identity, reconcile its applied history row on every deployed database before running the new binary.
3. Use the editor for portable schema changes. For handwritten statements call `s.SQL(...)` once per statement in the appropriate method. Use `s.Dialect()` for engine-specific behavior. Check both directions against the original SQL, then remove the converted SQL files. The runner reads the compiled Go catalog.
4. Run `forj render` and commit the Go files and `migrations/migration_catalog_gen.go`. The renderer refreshes the catalog after hand edits or moves. For subsequent changes `forj make:migration add_invoice_status` creates the source and refreshes the catalog together.
5. On a restored database run `forj migrate --dry-run` for each App and connection. Confirm applied entries stay out of the preview, test a rollback and reapply, and compare the schema with a fresh install before deploying. Take a new backup after upgrading so the backup records the new migration sources.

## SQLite foreign keys

New database-backed Projects seed `DB_SQLITE_FOREIGN_KEYS=true` in their environment. Existing environments retain their setting. Before enabling enforcement on an existing SQLite database, run `PRAGMA foreign_key_check` and repair any rows it reports. Set `DB_SQLITE_FOREIGN_KEYS=true` and restart the App so every pooled connection opens with enforcement enabled. A custom `DB_DSN` controls its own pragmas. Include `_pragma=foreign_keys(1)` in that DSN when you need enforcement.

## Interrupted MySQL or MariaDB migrations

These engines can commit DDL before the history write. An interrupted attempt leaves its name and direction in `migration_attempts` and blocks further applies and rollbacks on that database. Inspect the reported statement number, the actual schema, and the `migrations` row. Restore the schema and data to their state before the attempt, or complete the intended change and reconcile its history row. Remove the matching attempt row only after verifying that schema and history agree. Run a preview before resuming.
