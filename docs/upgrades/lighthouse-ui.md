# Lighthouse UI bundles

Fresh Projects serve the bundle in `github.com/goforj/goforj/lighthouseui`. Existing Projects keep serving `internal/lighthouse/ui/dist` after a render, including customized bundles. To adopt the shared bundle, verify and archive the old stock directory, then render again. Keep a customized bundle until you deliberately retire it.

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
  'lighthouse/ui|ui/dist|uiAssets|uiFS|readAsset|lookupUIAsset' \
  . --glob '!.git/**'
```

Review each result, especially `go:embed` directives, `ui_custom.go`, frontend build output paths, package scripts, CI, Dockerfiles, and owner hooks in `.goforj.yml`. When the old directory is absent, `internal/lighthouse/ui.go` selects `lighthouseui.Lookup`. When it exists, the renderer keeps a local embed and the original `uiFS`, `uiAssets`, and byte-oriented `readAsset` helpers. A custom lookup, embed, or build hook can still depend on the old directory even when its contents match stock. Update or retire those owner references deliberately before removing the directory. The shared `readAsset` compatibility helper returns a byte copy. If owner code mutates its result to change the dashboard, move that customization into an owner lookup before retiring the local bundle. Keep unrelated frontend bundles and their build hooks.

4. After verifying the stock contents and resolving owner references, move the entire old directory to an archive outside the Project:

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

Confirm that `internal/lighthouse/ui/dist` remains absent after rerender and build, and that `ui.go` selects `lighthouseui.Lookup`. If a hook recreates the directory, inspect that hook before repeating cleanup. Review the rendered diff and check that unrelated frontend assets remain intact.

If verification fails, preserve the failure diff, restore the archived bundle, and restore owner files you changed to their saved pre-cleanup contents. Render and rebuild again. Confirm the previous dashboard before retrying the migration.

6. Start the rebuilt App using your normal development configuration. Open `/lighthouse` and authenticate as usual. In the browser's Network panel, verify that the HTML and its referenced `/lighthouse/assets/*.js` and `*.css` requests return 200 with the expected UI. Request `/lighthouse/assets/missing-cleanup-check.js` in the same authenticated session and verify a 404. GoForj's temporary-project integration tests check HTML and asset bytes, content types, and missing-asset responses. Rendering preserves application-owned `ui_test.go` files and does not install that framework regression suite. Commit the reviewed Project changes after these checks. Keep or remove the external archive according to your backup needs.

## Keep a customized bundle

Leave `internal/lighthouse/ui/dist` in place. An ordinary render keeps that directory active without requiring an owner hook. The local lookup retains the released scope of root files and immediate `assets/` files, regardless of extension. Nested files do not become asset routes. The directory must contain a regular `index.html` and a nonempty `assets` directory. If the directory or index is malformed, rendering fails instead of selecting the stock dashboard. Repair the bundle, or review and archive it before rendering again.

After rendering, inspect `internal/lighthouse/ui.go`. A `go:embed ui/dist/* ui/dist/assets/*` directive and `lookupLocalUIAsset` select the local bundle. A `lighthouseui.Lookup` assignment selects the shared bundle. The presence of old assets on disk, a successful build, or matching screenshots alone does not prove which lookup serves requests. The clean render snapshot shows the shared adapter, so verify the actual generated `ui.go` and a known dashboard asset in an existing Project.

Run `forj build` and `go test ./internal/lighthouse`. Open Lighthouse and verify a marker unique to your customized UI and the bytes of its referenced assets. Render again and check that the bundle and application-owned files remain unchanged.

### Retain an explicit owner override

The renderer preserves `ui_custom.go` and other application-owned files. The local or shared default lookup is initialized before owner `init` functions run. An existing initializer that assigns `lookupUIAsset` keeps precedence. A file named `ui_custom.go` with unrelated helpers does not select the shared bundle.

Keep override code separate from generated `ui.go`. Use distinct names for an owner cache or embed instead of redeclaring `uiFS`, `uiAssets`, or `readAsset`. Return an `io.WriterTo` from the lookup and create a new reader for each request. Reusing one `bytes.Reader` would share its position across requests.

If an application-owned file duplicates the generated `uiFS`, `uiAssets`, or `readAsset` declarations, save a copy and remove those duplicate declarations. Retain your owner helpers and lookup assignment. The generated `ui.go` supplies those names for local bundles. Existing `readAsset` callers still receive `[]byte`.

An explicit override can continue serving local assets after the old directory is archived. Review that initializer and its embed before treating the Project as converted. Retire the override deliberately if you want the shared lookup to handle requests.
