# Lighthouse UI bundles

Generated Projects import the compiled Lighthouse UI from `github.com/goforj/goforj/lighthouseui`. Run `forj render` and rebuild the App to adopt the shared bundle. Rendering preserves existing `internal/lighthouse/ui/dist` files but stops serving them by default.

If you customized that bundle, preserve its current serving behavior before rendering:

1. Rename `internal/lighthouse/ui.go` to `internal/lighthouse/ui_custom.go`. Keep its existing embed, asset map, and initialization code.
2. Add `bytes`, `fmt`, and `io` to that file's imports alongside `embed`.
3. Append this initializer to `ui_custom.go`:

```go
// init selects the App-owned bundle after its asset cache is populated.
func init() {
	lookupUIAsset = func(name string) (io.WriterTo, error) {
		data, ok := uiAssets[name]
		if !ok {
			return nil, fmt.Errorf("asset not found: %s", name)
		}
		return bytes.NewReader(data), nil
	}
}
```

Run `forj render`, then `forj build` and `go test ./internal/lighthouse`. Open Lighthouse and verify your customized UI. Rendering preserves `ui_custom.go` and your bundle. Keep the bundle's build process and asset paths aligned with its embed directive.
