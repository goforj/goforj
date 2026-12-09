# Move SQL fingerprinting to the framework

New Projects with database metrics call `github.com/goforj/goforj/fingerprint` directly from `internal/resources/database/metrics_logger.go`. Existing Projects keep using each of the three fingerprint helpers below while its declaration is present. Rendering leaves existing helper files and tests in place.

## Before rendering an existing Project

The generated logger now calls `operation, target := fingerprint.Statement(query)`. For example, `SELECT id FROM users` returns `"query", "users"`. If App code or App-owned tests call the old logger's private classifiers, update those callers before rendering. From the Project root, run this search. Use `internal/database` if the Project still has the flat layout.

```sh
rg -n 'classifyDB(Operation|Target)|firstDBIdentifierAfterKeyword|sanitizeDBIdentifier' internal/resources/database
```

The renderer replaces the stock definitions in `metrics_logger.go` and the stock classifier tests in `connections_test.go`. For other callers, use `operation, _ := fingerprint.Statement(query)` or `_, target := fingerprint.Statement(query)` if you only need one label. If owner code calls either lower-level identifier helper or depends on a customized classifier, copy the behavior it needs into an App-owned file before rendering. Keep its tests there too. A Project that intentionally changed operation or target labels in the generated logger must also carry that customization into its logger wiring. The stock logger takes both labels from `fingerprint.Statement`.

## Remove the stock fingerprint helpers

1. Identify the CLI release that generated the local files. Compare `internal/resources/database/fingerprinting.go` and `fingerprinting_test.go` with the rendered output of that release. Check version control for edits. For Projects that still use `internal/database`, complete the [resource package migration](../../UPGRADING.md#internal-resource-packages) first.
2. Check the database package for callers of the functions, constants, and variables declared in those files, including App-owned tests. Use the following framework calls in App-owned code. Port any custom logic or private helpers you still need to an App-owned file and keep their tests. A retained helper with its original name continues to supply that result to the logger, even in a renamed file. For a build-tagged override, provide the helper on every target your App builds.

| Old local call | Framework call |
| --- | --- |
| `fingerprintDBQuery(query)` | `fingerprint.SQL(query)` |
| `dbQueryShapeLabel(query)` | `fingerprint.Label(query)` |
| `dbQueryInspectShape(query)` | `fingerprint.Inspect(query)` |

3. Once the remaining files are verified stock and their callers are migrated, move them outside the Project. From the Project root, run:

```sh
archive=$(mktemp -d)
mv internal/resources/database/fingerprinting.go internal/resources/database/fingerprinting_test.go "$archive/"
forj render
go test ./...
go build ./...
```

4. With database metrics enabled, check that `metrics_logger.go` calls `fingerprint.Statement` and the expected fingerprint helpers. Run `forj render` again and verify that both archived files stay absent. Include their removal in the upgrade commit.

The shared implementation preserves the existing query IDs and diagnostic text. SQL comments and PostgreSQL dollar-quoted text can appear in diagnostic output. For `SELECT id FROM users WHERE id = 42`, the ID is `9c2dc35a` and both diagnostic strings are `select id from users where id = ?`.
