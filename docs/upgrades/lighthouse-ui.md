# Lighthouse UI bundles

Fresh Projects serve the bundle in `github.com/goforj/goforj/lighthouseui`. Existing Projects keep serving `internal/lighthouse/ui/dist` after a render, including customized bundles. To adopt the shared bundle, verify and archive the old stock directory, then render again. Keep a customized bundle until you deliberately retire it.

## Connect to Lighthouse

Open `http://localhost:3000/lighthouse` on the host running the App. Use the App's HTTP port if it differs. The dashboard, sign-in, API, and all three WebSocket endpoints accept direct loopback connections by default. The rest of the App keeps its configured listener.

For a deployment with agents on other hosts, a container gateway, or an operator reverse proxy, set `LIGHTHOUSE_ALLOW_REMOTE=true` on the **App serving Lighthouse** and restart it. Keep `LIGHTHOUSE_SECRET` configured on both the server and agents. Restrict ingress to the operator network and use HTTPS and WSS. Existing remote agents receive 404 until the server opts in. Setting `LIGHTHOUSE_URL` on an agent only selects its destination.

In the default mode, use `localhost` or a loopback IP in the URL. The server checks both TCP endpoints and rejects forwarded requests. Keep public proxies from forwarding the Lighthouse path. A local relay that rewrites the host and removes all proxy headers is indistinguishable from a local client.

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
  'lighthouse/ui|ui/dist|uiAssets|uiFS|readAsset' \
  . --glob '!.git/**'
```

Review each result, especially `go:embed` directives, `ui_custom.go`, frontend build output paths, package scripts, CI, Dockerfiles, and owner hooks in `.goforj.yml`. Check any code that changes `uiAssets` or mutates bytes from `readAsset`. Keep those changes with the local bundle or retire them before switching to the stock dashboard. After the switch, existing `readAsset` callers receive a private copy of the stock bytes.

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

Confirm that `internal/lighthouse/ui/dist` remains absent after rerender and build, and that `internal/lighthouse/server.go` calls `lighthouseui.Mount(group)`. If a hook recreates the directory, inspect that hook before repeating cleanup. Review the rendered diff and check that unrelated frontend assets remain intact.

If verification fails, preserve the failure diff, restore the archived bundle, and restore owner files you changed to their saved pre-cleanup contents. Render and rebuild again. Confirm the previous dashboard before retrying the migration.

6. Start the rebuilt App using your normal development configuration. Open `/lighthouse` and authenticate as usual. In the browser's Network panel, verify that the HTML and its referenced `/lighthouse/assets/*.js` and `*.css` requests return 200 with the expected UI. Request `/lighthouse/assets/missing-cleanup-check.js` in the same authenticated session and verify a 404. GoForj's temporary-project integration tests check HTML and asset bytes, content types, and missing-asset responses. Rendering preserves application-owned `ui_test.go` files and does not install that framework regression suite. Commit the reviewed Project changes after these checks. Keep or remove the external archive according to your backup needs.

## Keep a customized bundle

Leave `internal/lighthouse/ui/dist` in place. An ordinary render keeps that directory active without requiring an owner hook. The local bundle retains the released scope of root files and immediate `assets/` files, regardless of extension. Nested files do not become asset routes. The directory must contain a regular `index.html` and a nonempty `assets` directory. If the directory or index is malformed, rendering fails instead of selecting the stock dashboard. Repair the bundle, or review and archive it before rendering again.

After rendering, `internal/lighthouse/ui.go` embeds your bundle and `internal/lighthouse/server.go` calls `uiAssets.Mount(group)`. The framework serves the files. The Project keeps the released `uiFS`, `uiAssets`, and `readAsset` names for existing owner code and tests.

Run `forj build` and `go test ./internal/lighthouse`. Open Lighthouse and verify a marker unique to your dashboard and the contents of a referenced asset. Render again and check the local bundle and owner files in your diff.
