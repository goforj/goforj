# CLI help rendering

GoForj uses `github.com/goforj/goforj/clihelp` to render framework, external CLI, and guided help. New Projects import this package in generated App assembly and preboot commands. Each App's `help_format` selection controls its formatter.

Existing Projects retain their local formatter when `internal/konghelp/help.go` exists. Generated App assembly and preboot commands import that package as `clihelp`, so local customizations remain active. GoForj does not overwrite or remove the local source.

Follow [the CLI help upgrade procedure](../docs/upgrades/clihelp.md) to compare behavior before and after an upgrade, or to migrate an existing Project to shared help.
