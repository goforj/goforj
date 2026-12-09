# Move CLI help to the framework

New Apps import `github.com/goforj/goforj/clihelp`. Existing Apps keep using their local formatter as long as `internal/konghelp/help.go` exists. If your App relies on a customized formatter, you can upgrade GoForj and run `forj render` with the directory in place.

## Remove the local copy

1. Compare the whole `internal/konghelp` directory with the template from the GoForj version that generated it. Include committed edits and extra files. If you rely on a customization, keep the local formatter or move that behavior to App-owned code first. To compare CLI behavior after the switch, capture root help, command help, preboot help, and an invalid command from each affected App.
2. Find callers with `rg -n 'internal/konghelp|konghelp\.' --glob '*.go' .`. In App-owned code, change the import to `github.com/goforj/goforj/clihelp` and update references such as `konghelp.FrameworkFormatter` to `clihelp.FrameworkFormatter`. The renderer updates generated callers.
3. From the Project root, archive the old directory outside the Project and run the target release's CLI.

   ```sh
   archive=$(mktemp -d)
   mv internal/konghelp "$archive/"
   forj render
   go build ./...
   go test ./...
   ```

4. Check that generated App assembly and preboot commands import the public package. Repeat the help and invalid-command checks for each App, including named Apps. Compare output and exit status. Render once more and confirm the old directory stays absent.

To return to the local formatter, restore the archived directory and any App-owned imports you changed, then run `forj render`.
