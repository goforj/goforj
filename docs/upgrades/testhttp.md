# Move an existing HTTP test client to the shared package

During the upgrade, replace a stock `internal/testhttp` package with `github.com/goforj/goforj/testing/testhttp` and remove the local directory. Keep the App-specific test facades under `internal/testing`. Rendering keeps those facades on the local client while the original `client.go` source or local `Client`, `Response`, or `New` declarations remain. Renaming or splitting production source files does not switch the facades to the public client.

Use this procedure to migrate an existing Web API Project. Use a target `forj` release that contains the shared package, and keep the previous renderer available for comparison. Run the migration in a disposable copy before applying the reviewed changes to your Project.

## Compare the complete legacy package

Record the Project's current status, including untracked files. Obtain a saved pristine render from the previous renderer and the same Project configuration, or create one in a separate temporary directory. Do not rerender your working Project to establish this baseline, because that can overwrite the edits you need to identify. Compare the entire `internal/testhttp` directory:

```sh
git status --short
diff -ru /path/to/pristine-old-render/internal/testhttp internal/testhttp
rg -n 'internal/testhttp|testhttp\.' --glob '*.go' .
```

A matching directory has no `diff` output. Exit code 1 means there are differences to review. Review every difference and every owner-written file, including companion files, tests, and fixtures. A clean Git status or a generated header does not prove that the package is unchanged. Customizations committed before this migration still matter. If you cannot establish the old render baseline, treat the package as customized and review it before removal.

Identify owner tests that import the local package directly, name `Client` or `Response`, or call custom methods through `app.New(t)`. Inspect import aliases and their qualified uses, including platform-specific source files. Check every App, including named Apps under `internal/testing/<app-name>`.

## Preserve owner behavior in a disposable copy

From the original Project root, create a copy that includes your current files:

```sh
migration=$(mktemp -d /tmp/testhttp-migration.XXXXXX)
cp -R . "$migration/project"
cd "$migration/project"
```

Keep required tools, configuration, and local module replacements usable in this copy. Run the existing tests first so you can distinguish migration failures from existing failures.

For an unchanged package, update owner-written imports of `<your-module>/internal/testhttp` to `github.com/goforj/goforj/testing/testhttp`. Both packages are named `testhttp`, so existing `testhttp.*` calls remain valid. Preserve explicit aliases or update every qualified use when changing an alias. Keep imports of the generated `internal/testing/<app-name>` packages. The public client retains `New`, `Get`, `PostJSON`, and the response accessors and assertions.

For a customized package, port each behavior before removing it. Move custom methods to owner-written helper functions or wrapper types outside `internal/testhttp`, and update their callers. For example, put this helper in `internal/testing/httphelpers/ready.go`:

```go
// Package httphelpers contains owner-written HTTP test helpers.
package httphelpers

import "github.com/goforj/goforj/testing/testhttp"

// Ready requests the App readiness endpoint.
func Ready(client *testhttp.Client) *testhttp.Response {
	return client.Get("/-/ready")
}
```

Import `<your-module>/internal/testing/httphelpers` in the owner tests. A former `app.New(t).OwnerReady()` call becomes `httphelpers.Ready(app.New(t).Client)`. Port custom response methods in the same way. You cannot add methods to imported types or aliases of those types. If a customization requires private client fields or changes request behavior that the public API cannot express, retain the local package until you have a compatible replacement. Move the relevant tests and fixtures with the helpers.

After reviewing the complete directory and porting owner code, archive the whole legacy directory outside the copied Project:

```sh
mv internal/testhttp "$migration/legacy-testhttp"
```

Do not remove only `client.go` and leave companion methods behind. Do not archive Go files elsewhere inside the Project, where `go test ./...` can still discover them. Keep the original Project and the archive until verification succeeds.

## Rerender and verify every App

Run a full render with the target CLI from the copied Project root:

```sh
/path/to/target-forj render
rg -n 'testhttp' internal/testing --glob '*.go'
go test ./...
go test -race -count=3 ./internal/testing/...
go build ./...
```

Each supported App facade should import `github.com/goforj/goforj/testing/testhttp`. The legacy directory should remain absent. Verify owner helper tests and the default and named App tests. Run these checks separately in every relevant nested Go module because `./...` does not cross module boundaries. Review `go.mod`, `go.sum`, generated wiring, and unrelated render changes before accepting the result. Do not hand-edit generated facade imports.

Rerender once more with the same target CLI, inspect the diff again, and repeat the tests. The second render should preserve the shared imports and owner helpers without introducing further migration changes. Apply only the reviewed migration changes to the original Project, then rerender and repeat verification there. Keep the local package instead if either the directory comparison or the tests leave custom behavior unresolved.
