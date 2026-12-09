# Migrate SQL query fingerprints and labels

During the upgrade, replace the stock SQL normalization implementation with calls to `github.com/goforj/goforj/sqlshape`. Keep the two database adapter files that the target CLI renders. They provide the App's existing call sites and tests. The shared package preserves eight-character fingerprints, redaction rules, 160-byte metric labels, and 2048-byte inspection labels.

Use a GoForj CLI release that includes `sqlshape`. For an unreleased checkout, configure [`render.module_replaces`](../context/rendering-and-smoke-workflow.md#module_replaces) to use that checkout before rendering. If your helpers still live under `internal/database`, complete the [resource namespace migration](../../UPGRADING.md#internal-resource-packages) first.

## Render and inspect the result

Review your working tree before running this command from the Project root:

```sh
forj render
```

The database render handles these files as a pair:

- `internal/resources/database/fingerprinting.go`
- `internal/resources/database/fingerprinting_test.go`

Each existing file must exactly match either the recognized released implementation or the current adapter. Windows line endings are accepted. When both files qualify and no owner code prevents conversion, the renderer replaces them with adapters and adapter tests. A missing file also qualifies, so a recognized remaining file allows the renderer to recreate both.

If either file has edits or unrecognized older contents, the renderer preserves both. A missing counterpart stays missing in that case. A mixture of recognized old and current files can convert when the surrounding database code is compatible.

The renderer also checks other Go files in the database package, including tests and files with build tags. Files whose names start with `.` or `_` are excluded, as they are from Go package builds. It preserves the pair if those files use private declarations that conversion would remove, declare names that conflict with the adapters, or cannot be parsed for this check. Local variables and methods with matching names do not block conversion. A symlink at either helper path also preserves the pair. A successful render does not prove conversion.

Open `fingerprinting.go` and check all three function bodies:

| Local function | Shared call |
| --- | --- |
| `fingerprintDBQuery(sql)` | `sqlshape.Fingerprint(sql)` |
| `dbQueryShapeLabel(sql)` | `sqlshape.Label(sql)` |
| `dbQueryInspectShape(sql)` | `sqlshape.Inspect(sql)` |

Delegation requires the import `github.com/goforj/goforj/sqlshape` and these calls in the implementation. An import in a test, a generated-file header, or unchanged output alone does not establish delegation. If those functions run normalization or hashing code in the Project, their behavior remains local. Check each function if the file mixes local and shared behavior.

## Convert a preserved pair deliberately

Keep the local pair until you have reviewed its differences. An older file can remain local even without application edits. The renderer recognizes specific released contents, not every historical version.

Before replacing the pair, inspect callers and tests in the database package. The three adapter functions above remain available. Private helpers such as `normalizeDBQueryFingerprint`, `normalizeDBInspectQuery`, and `normalizeDBSQL` are removed, along with their scanners, safety checks, and length constants. `sqlshape` exports only `Fingerprint`, `Label`, and `Inspect`.

Rewrite tests around `Fingerprint`, `Label`, and `Inspect` where those results express the required behavior. If application code needs a removed helper or customized normalization, retain that code and its dependencies in an application-owned file, under names that do not duplicate the adapters. Preserve its tests in a separate application-owned test file. Do not replace private normalization calls with a hash or label unless that result meets the caller's needs. Keep the local pair if its custom behavior must still determine the adapter results.

Once those callers and tests are ready, save each existing file in the pair outside the Go source tree. Remove any remaining originals and run `forj render` again. The renderer creates the shared adapters and adapter tests. Recheck the three function bodies and review the complete diff before accepting the conversion. If compatibility is unresolved, restore the saved files.

## Verify behavior and repeatability

From the Project root, run:

```sh
go test ./...
go build ./...
```

The tests, including database and enabled metrics tests, and the build should pass. Keep application-specific assertions for representative SQL, redacted values, fingerprint keys, and truncation boundaries.

Run `forj render` once more and check that the helper pair has no further diff. For a preserved customized pair, verify that both files remain unchanged.
