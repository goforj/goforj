# Move HTTP tests to the framework client

Tests that call `app.New(t).Get(...)` can keep that call. The generated App facade under `internal/testing/<app-name>` now embeds the client from `github.com/goforj/goforj/testing/testhttp`.

## Remove a stock client

1. Compare the entire `internal/testhttp` directory, including untracked files, with a pristine render from the CLI version that generated it. Check the Project history for App-specific edits. If you find a difference or cannot verify the original, review the custom-client guidance below.
2. Search for direct imports with `rg -n '/internal/testhttp"' --glob '*.go'`. In App-owned code, switch those imports to `github.com/goforj/goforj/testing/testhttp`. Both packages use the name `testhttp`. The renderer updates generated facades for you.
3. Move the verified stock directory outside the Project. From the Project root, run the following commands using the upgraded CLI.

```sh
archive=$(mktemp -d)
mv internal/testhttp "$archive/"
forj render
go test ./...
go build ./...
```

Run the tests in any nested App modules as well. Check that the supported App facades import the framework client. Render once more and confirm the old directory stays absent. Include its removal and the import updates in the upgrade commit.

If a handler inspects incoming requests, the shared client now passes the path and query in `r.RequestURI`, just as an HTTP server does. For `Get("/items?page=2")`, that value is `/items?page=2`. Use `r.Host` for the host and `r.TLS` to check for HTTPS.

## Keep custom client behavior

The renderer keeps using the local package when its production sources declare both `Client` and `New`, including declarations split across files. Keep that package if your tests depend on custom behavior. Rendering leaves its files alone.

To retire a customized package, move the behavior and its tests to App-owned helpers first. For example, a method called as `app.New(t).OwnerReady()` can become a function in `internal/testing/httphelpers`:

```go
// Package httphelpers contains the App's HTTP test helpers.
package httphelpers

import "github.com/goforj/goforj/testing/testhttp"

// Ready requests the App's readiness endpoint.
func Ready(client *testhttp.Client) *testhttp.Response {
	return client.Get("/-/ready")
}
```

Update the caller to `httphelpers.Ready(app.New(t).Client)`. Port any custom response methods and fixtures the same way. Once the callers use the new helpers, archive the old package and verify the migration as above.
