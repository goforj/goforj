# CLI help rendering

GoForj uses `github.com/goforj/goforj/clihelp` to render framework, external CLI, and guided help. New Projects import this package in generated App assembly and preboot commands. Each App's `help_format` selection controls its formatter.

Existing Projects retain their local formatter when `internal/konghelp/help.go` is importable or another production Go file declares a formatter function or variable. Detection includes platform-specific and tagged source across renderer hosts, but excludes test files, generator programs, and files with a standalone `ignore` build tag. Unreadable or malformed local source stops rendering before files change. Generated App assembly and preboot commands import that package as `clihelp`, so local customizations remain active. GoForj does not overwrite or remove the local source.

Follow [the CLI help upgrade procedure](../docs/upgrades/clihelp.md) to compare behavior before and after an upgrade, or to migrate an existing Project to shared help.
