# Lighthouse UI bundles

During the upgrade, switch Lighthouse to the bundle in `github.com/goforj/goforj/lighthouseui` and remove the stock `internal/lighthouse/ui/dist` directory from the Project. The target renderer switches the default asset lookup and leaves old assets on disk. If your App serves a customized bundle, follow [Keep a customized bundle](#keep-a-customized-bundle) before the first render.

## Remove an old stock bundle

The old compiled bundle occupies about 1.66 MiB. Rendering leaves it in place because GoForj cannot determine whether you customized it. Remove it from the Project only after checking its contents and references.

1. Save your current work and inspect the Project's Git status. Identify the GoForj release that last produced your local bundle. Compare against that release's output, not the new shared bundle. If the release is unknown, keep the bundle until you can establish its origin.
2. Obtain a clean checkout of that prior release outside the Project. For example, if the bundle came from `v0.45.5`, run these commands from the Project root:

```sh
prior_version=v0.45.5
reference=$(mktemp -d /tmp/goforj-ui-reference.XXXXXX)
git clone --depth 1 --branch "$prior_version" \
  https://github.com/goforj/goforj.git "$reference/framework"
find internal/lighthouse/ui/dist -type l -print
diff -ru -- "$reference/framework/templates/internal/lighthouse/ui/dist" \
  internal/lighthouse/ui/dist
```

`find` must print no symbolic links. `diff` must exit with status 0 and no output before you treat the directory as stock. The recursive comparison includes hidden files and files Git does not track. A changed file, extra file, missing file, or symbolic link requires review. If anything differs, follow [Keep a customized bundle](#keep-a-customized-bundle) or explicitly decide to retire the customization. Do not overwrite differences with the reference output.

3. Inspect references in the Project, including hidden and ignored files. From the Project root, run:

```sh
rg --hidden --no-ignore -n \
  'lighthouse/ui|ui/dist|uiAssets|uiFS|lookupUIAsset' \
  . --glob '!.git/**'
```

Review each result, especially `go:embed` directives, `ui_custom.go`, frontend build output paths, package scripts, CI, Dockerfiles, and owner hooks in `.goforj.yml`. The new `internal/lighthouse/ui.go` uses `lighthouseui.Lookup` by default. A custom lookup, embed, or build hook can still depend on the old directory even when its contents match stock. Update or retire those owner references deliberately before removing the directory. Keep unrelated frontend bundles and their build hooks.

4. After adopting the shared lookup and resolving owner references, move the entire old directory to an archive outside the Project:

```sh
archive=$(mktemp -d /tmp/goforj-ui-archive.XXXXXX)
mv internal/lighthouse/ui/dist "$archive/dist"
printf 'Old Lighthouse bundle archived at %s\n' "$archive/dist"
```

The move includes hidden, ignored, and untracked files. Keep the archive until verification is complete. Do not use `git clean`, a wildcard deletion, or a Git-only file list to remove the bundle. Review the resulting tracked deletions with `git status --short` and `git diff --stat`.

5. From the Project root, run:

```sh
forj render
forj build
go test ./internal/lighthouse -count=1
```

Confirm that `internal/lighthouse/ui/dist` remains absent after rerender and build. If a hook recreates it, inspect that hook before repeating cleanup. Review the rendered diff and check that unrelated frontend assets remain intact.

6. Start the rebuilt App using your normal development configuration. Open `/lighthouse` and authenticate as usual. In the browser's Network panel, verify that the HTML and its referenced `/lighthouse/assets/*.js` and `*.css` requests return 200 with the expected UI. Request `/lighthouse/assets/missing-cleanup-check.js` in the same authenticated session and verify a 404. The generated Lighthouse tests also check HTML and asset bytes, content types, and missing-asset responses. Commit the reviewed Project changes after these checks. Keep or remove the external archive according to your backup needs.

## Keep a customized bundle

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
