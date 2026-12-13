# Move App commands to typed definitions

Upgrade the CLI and the Project's `goforj.dev` module together. The new templates use `goforj.dev/command` v0.2.0 and the maker implementations from the matching framework release. Go 1.27 is already required by the framework.

## Inventory the Project

Work in a disposable copy or a clean branch. Record each App's help and the output of commands that scripts depend on. Include aliases, required arguments, defaults, environment overrides, exit codes and flags after `--`. Search for registrations, parser hooks and custom help.

```sh
rg -n 'Signature\(\) string|cmd:""|goforj:"|alecthomas/kong|internal/konghelp|\*cmd.Context' -g '*.go'
```

Compare generated files with the templates from the previous release. Port any local changes and their tests before replacing stock files. A render keeps App-owned files such as `app/commands.go`. It cannot infer which of your fields to expose.

## Convert each command

Add `"goforj.dev/command"` to the imports. Keep the constructor and service dependencies. Remove parser tags and replace `Signature() string` with a method that binds the receiver's fields.

```go
// SyncCmd imports reports from a file.
type SyncCmd struct {
    File      string
    BatchSize int
    DryRun    bool
}

// Define keeps the public spelling stable for scripts and shell completion.
func (c *SyncCmd) Define(cmd *command.Command) {
    cmd.Name("reports:sync")
    cmd.Summary("Import reports from a file")
    cmd.Alias("reports:import")
    cmd.Arg(&c.File).Help("File to import")
    cmd.Flag(&c.BatchSize).Short('b').Default(500).Env("REPORT_BATCH_SIZE")
    cmd.Flag(&c.DryRun).Help("Preview without saving")
}
```

Arguments are required unless you call `.Optional()`. Flags are optional unless you call `.Required()`. Use `.Name("queue")` to keep `--queue` when the field is `Queues`. Use `.In("csv", "json")` for choices and `.Passthrough()` on a trailing `[]string` for arguments forwarded to another program. For an existing `Help() string` method, add `cmd.Description(c.Help())` in `Define`.

Keep definitions free of side effects. Root help can call them on zero-value commands before Wire runs. Use literal names and direct field references so `forj` can read help and complete flags from source without compiling the App. Dynamic declarations can require the compiled App for help and may be absent from source completion.

Keep `Run() error` or `Run(ctx context.Context) error`. For invocation metadata use `Run(cmd *command.Command) error` and pass `cmd.Context()` to services. Replace handlers that relied on parser-injected parameters with constructor dependencies. A wired App passes a `*cmd.Context` as its standard context. If you previously accepted `Run(c *cmd.Context)`, use `c := ctx.(*cmd.Context)` at the wired handler boundary and supply `cmd.NewContext` in direct tests.

Replace the old `goforj:"preboot"` or `goforj:"skip_boot"` marker with an empty `Preboot()` method only for commands that can run without wired services.

## Expose the commands in each App

Edit `app/commands.go` and each `app/<app>/commands.go`. Add the command import, remove `cmd:""` from command fields and keep `NewCommands` and the Wire providers. List every public and hidden command on the existing receiver. For example, an App with three commands uses the following method.

```go
// CommandList exposes this App's wired command instances.
func (r *Commands) CommandList() []command.Definition {
    return []command.Definition{
        &r.AboutCmd,
        &r.HelloWorldCmd,
        &r.ReportsSyncCmd,
    }
}
```

Keep one entry per line in the returned slice so `forj make:command` can add and remove entries. Leave generated `root_cmd.go` and `make_commands.go` to the renderer. The root combines this list with enabled runtime commands and makers.

## Preserve custom help

Keep `render.help_format` unchanged. If you own `internal/konghelp`, follow the [help migration guide](clihelp.md). The formatter now takes `(io.Writer, command.Help) error` and the standalone printer takes `(io.Writer, *command.Help)`. Port template fields to `Name`, `Path`, `Summary`, `Description`, `Commands`, `Args` and `Flags`. Update `CommandParseError` to accept `*command.Help` or delegate it to `goforj.dev/cli/help.CommandParseError`. The deprecated `goforj.dev/clihelp` path uses the same new types.

## Rebuild and compare

Run the following in the upgraded Project. Replace `reports:sync` with a real command. Repeat the build and checks for each named App.

```sh
forj render
go mod tidy
forj build -o bin/app
go test ./...
bin/app --help
bin/app make:command --help
bin/app reports:sync --help
forj __complete reports:sync --
```

Check a successful invocation and invalid input against the saved results. App usage errors still exit with status 80. Diagnostic wording can change. Check `go mod why -m github.com/alecthomas/kong` before removing any remaining dependency used by other packages.
