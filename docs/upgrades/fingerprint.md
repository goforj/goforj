# Move SQL fingerprinting to the framework

New Projects with database metrics call `github.com/goforj/goforj/fingerprint` directly from `internal/resources/database/metrics_logger.go`. Existing Projects keep using each local helper while its declaration is present. Rendering leaves existing helper files and tests in place.

## Remove the stock helpers

1. Identify the CLI release that generated the local files. Compare `internal/resources/database/fingerprinting.go` and `fingerprinting_test.go` with the rendered output of that release. Check version control for edits. For Projects that still use `internal/database`, complete the [resource package migration](../../UPGRADING.md#internal-resource-packages) first.
2. Check the database package for callers of the functions, constants, and variables declared in those files, including App-owned tests. Use the following framework calls in App-owned code. Port any custom logic or private helpers you still need to an App-owned file and keep their tests. A retained helper with its original name continues to supply that result to the logger, even in a renamed file.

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

4. With database metrics enabled, check that `metrics_logger.go` calls the expected functions. Run `forj render` again and verify that both archived files stay absent. Include their removal in the upgrade commit.

The shared implementation preserves existing query IDs and redaction. For `SELECT id FROM users WHERE id = 42`, the ID is `9c2dc35a` and both diagnostic strings are `select id from users where id = ?`.
