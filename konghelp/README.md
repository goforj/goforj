# Kong help rendering

GoForj uses `github.com/goforj/goforj/konghelp` to render framework, external CLI, and guided help. New Projects import this package in generated App assembly and preboot commands. The Project's `help_format` selection controls the formatter.

## Migrate an existing Project

Rerendering preserves the local formatter when `internal/konghelp/help.go` exists. Generated App assembly and preboot commands continue to import the Project's `internal/konghelp` package, including your customizations. GoForj does not overwrite or remove those files.

To switch an existing Project to shared help:

1. Review the local formatter customizations. Port any behavior you need before replacing the package.
2. Find application-owned imports of the local package with `rg 'internal/konghelp' --glob '*.go'`. Update those imports to `github.com/goforj/goforj/konghelp`, or move the customized implementation to a different package and update its callers.
3. Archive the old `internal/konghelp` directory outside the Project, or remove it after preserving the source you need.
4. Run `forj render` from the Project root. Generated App assembly and preboot commands now import the shared package.
5. Run `go test ./...` and rebuild your App binaries. Check root help and command help with `<binary> --help` and `<binary> <command> --help`.

Keep the local package in place if you want generated CLI help to retain its current behavior.
