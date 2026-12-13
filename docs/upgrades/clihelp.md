# Move CLI help to the framework

During the upgrade, switch Apps with a stock `internal/konghelp` package to `goforj.dev/cli/help` and remove the local directory. Rendering keeps the local formatter active while `internal/konghelp/help.go` is importable or another production Go file declares `FrameworkFormatter`, `ExternalCLIFormatter`, or `GuidedFormatter`. Renamed and split owner implementations remain active. Test files, generator programs, and standalone `ignore`-tagged files do not activate local formatting. Documentation-only remnants do not activate it after the marker is removed. If the App relies on custom help output, preserve that behavior before switching.

For the typed command release, also [port custom formatter signatures](commands.md#preserve-custom-help) before rebuilding. Keeping the local package preserves ownership. It does not adapt older parser types.

## Rehearse in a disposable copy

Record `git status --short`, then copy the Project, including current uncommitted and untracked files, before changing it:

```sh
migration=$(mktemp -d /tmp/clihelp-migration.XXXXXX)
cp -R . "$migration/project"
cd "$migration/project"
```

Keep required configuration and local module replacements usable in this copy. Run the existing build and tests before migration. Use the previous renderer only in a separate pristine Project to establish a baseline, because rendering over the working Project can overwrite the customizations you need to identify.

## Remove the local copy

1. Compare the whole `internal/konghelp` directory with the template from the GoForj version that generated it. Include committed edits and extra files. If you rely on a customization, keep the local formatter or move that behavior to App-owned code first. To compare CLI behavior after the switch, capture root help, command help, preboot help, and an invalid command from each affected App.
2. Find callers with `rg -n 'internal/konghelp|konghelp\.' --glob '*.go' .`. In App-owned code, change the import to `goforj.dev/cli/help` and update references such as `konghelp.FrameworkFormatter` to `help.FrameworkFormatter`. The renderer updates generated callers.
3. From the Project root, archive the old directory outside the Project and run the target release's CLI.

   ```sh
   mv internal/konghelp "$migration/legacy-konghelp"
   /path/to/target-forj render
   go build ./...
   go test ./...
   ```

4. Check that the generated parser in `internal/cmd/preboot.go` imports the public package. Repeat the help and invalid-command checks for each App, including named Apps. Compare output and exit status. Render once more with the same target CLI, repeat the checks, and confirm the old directory stays absent and no further migration changes appear. Run the build and tests separately in each relevant nested Go module.

Apply only the reviewed changes to the original Project, then render and repeat verification there. Keep the local formatter if any behavior remains unresolved. To return to the local formatter in the disposable copy, restore the archived directory and any App-owned imports you changed, then rerender with the target CLI.
