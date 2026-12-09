# Upgrade CLI help

New Projects use `github.com/goforj/goforj/clihelp`. Existing Projects keep their local formatter while `internal/konghelp/help.go` exists. Generated App assembly and preboot commands import the local package as `clihelp`. Application-owned imports and `konghelp.*` identifiers continue to work unchanged.

## Preserve existing help

Before upgrading GoForj or rerendering, save a baseline with your current CLI and Project source. Use the same environment, terminal settings, binary paths, and command arguments for both captures. Keep the baseline outside the Project so rendering and cleanup cannot replace it.

1. Run the current Project's `go test ./...`. Build every App, including named Apps, and keep its current binary. For the conventional layout, `go list -f '{{if eq .Name "main"}}{{.ImportPath}}{{end}}' ./cmd/...` lists the App entry points. Include any entry points you keep elsewhere.
2. For every binary, capture stdout, stderr, and exit status for root help, representative command help, and invalid arguments. Include a preboot command such as `make:command --help`, plus commands affected by your formatter customizations. Save the exact commands and binary paths with the captures. A successful build alone does not establish equivalent help behavior.
3. Record `git status --short` and preserve the existing `internal/konghelp` sources and owner-authored callers. Review local edits before proceeding. Do not reset, delete, or replace these files to make an upgrade pass.
4. Upgrade GoForj and run `forj render`. Generated imports should use `clihelp "<module>/internal/konghelp"`. Verify that the local package and owner-authored callers have no changes.
5. Run `go test ./...` and rebuild every App into the same binary paths used for the baseline. Repeat the recorded commands. Compare stdout, stderr, and exit status with the baseline, including the customized output. Investigate any difference before removing local source.
6. Save the rendered source diff, then run `forj render` again. The second render must leave the generated help imports and owner sources unchanged. Rebuild every App and repeat the help checks if the second render changes executable source.

If you have already upgraded without a baseline, keep the local package. Reproduce the previous Project and CLI revision in a separate checkout to capture the baseline before attempting cleanup. Do not infer compatibility from unchanged filenames or passing compilation.

## Switch to shared help

Migrating to shared help is optional. Keep the local package if its behavior must remain active. Complete the baseline comparison above before changing any owner imports or removing the package.

1. Review the complete local package against shared `clihelp`, including helper files and custom functions. Decide which custom behavior to keep. Move required custom functionality to an owner-controlled package and update its callers before retiring the old package. If generated CLI help still requires the local formatter, stop here and keep it.
2. Find all local imports and qualified uses with `rg -n 'internal/konghelp|konghelp\.' --glob '*.go' .`. Inspect imports with explicit aliases too, then find uses of each alias. Include generated source in the review, but change durable generated behavior through its owning template or generator.
3. Update owner-authored callers to import `github.com/goforj/goforj/clihelp` and use `clihelp.*` identifiers. If the new name conflicts with another import, choose a deliberate alias and update every qualified use. Changing only the import path leaves default `konghelp.*` references unresolved. Callers of custom functions must use the owner-controlled replacement package.
4. Archive the entire `internal/konghelp` directory outside the Project. Remove it only after preserving the source and confirming that no caller needs it. Removing only `help.go` can leave partial or unused package source behind.
5. Run `forj render`. Verify that generated App assembly and preboot commands import `github.com/goforj/goforj/clihelp` without a legacy alias. Review all App entry points and check for remaining local imports and identifiers.
6. Run `go test ./...` and rebuild every App. Repeat the saved baseline commands at the same binary paths. Compare stdout, stderr, and exit status. Record any intended change from retiring a customization and confirm that the change matches your migration plan. Restore the archived package and callers if a required behavior is missing.
7. Run `forj render` again and verify that the second render makes no further source changes. Repeat tests, all App builds, and the baseline checks before accepting the cleanup.
