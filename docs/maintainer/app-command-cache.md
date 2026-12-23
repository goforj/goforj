# App command cache

When you run `forj route:list` twice in an unchanged web App, the second invocation can start the validated executable directly. Bare `forj`, delegated App commands, and `forj run` share this cache on macOS and Linux. Each App has its own manifest. Changing command arguments does not require another build.

## How root help selects an executable

In a generated Project, bare `forj` checks each source App before it runs the App's `--help`. A source App needs both its `cmd/<name>/main.go` entrypoint and its composition directory. The default App uses `app/`. Named Apps use `app/<name>/`. A standalone tool under `cmd/` without that directory does not trigger a build.

[Root help](../../cli/current_help.go) prepares Apps in sequence because generation and indexing share Project files and read the active App from the environment. The 1.5 second timeout applies to each help process after validation. A failed build prints a warning and falls back to commands discovered in source. The fallback can omit commands registered at runtime. Binary-only Apps still supply their own help.

Use `forj --help` to inspect source App registrations without building or running those Apps. Shell completion also uses source discovery. Help display settings stay out of the build fingerprint so a subsequent App command can reuse the executable.

## What a cache hit checks

[RunCmd.Run](../../internal/build/run_cmd.go) reads `bin/.forj-build-cache/app.run/app.receipt` for the default App. For a named App, both occurrences of `app` use the App name. The receipt contains relative paths, an input digest, and metadata for the executable and published API files.

[The input check](../../internal/build/run_inputs_unix.go) reads the saved paths directly. It checks the device, inode, mode, size, modification time, and change time. A directory stamp detects additions, removals, and renames. A file's change time catches a same-size edit even if an editor restores its modification time.

The check also covers the Project root, selected package, CLI and Go executables, module files, Project configuration, environment files, selected build variables, and Git revision. A new `go.mod` above a dependency invalidates the manifest even if the package directory stays unchanged. A hit skips generation, asset preparation, Wire, API indexing, and Go subprocesses. Its cost grows with the number of tracked paths. It does not walk the Project tree.

## When the manifest changes

| Change | Next launch |
| --- | --- |
| Edit a Go function or change an import | Run preparation and rediscover the dependency graph. |
| Add a file in a tracked package or embed directory | Check the directory change and resolve the package and embed patterns again. |
| Edit a configured frontend source | Let asset preparation check the bundle before validating the executable. |
| Change a file inside an unrelated directory | Keep the existing manifest. Adding the directory itself under a tracked package can cause one miss. |
| Remove the receipt, replace the executable, or change a published API file | Validate again before saving a new receipt. |

On a miss, [manifest discovery](../../internal/build/run_manifest.go) runs after preparation. It uses `go list -deps -f` to request local package directories and embed patterns. It inspects direct compiler inputs in those packages and the configured Wire directories. Recursive discovery stays within matched embed trees and configured frontend inputs, including starter views for templ. Frontend discovery skips `node_modules`. An explicit Go embed can still include files there.

[Executable selection](../../internal/build/run_cache.go) asks Go whether an existing App binary is current. A miss can reuse a build from `forj dev`. When compilation is necessary, the CLI keeps its own binary in the cache so a command does not publish a dev restart.

The CLI locks the launch path until the child starts. A help probe holds the lock until it exits or times out. If another command owns the lock, the caller can use a private launch path. The CLI publishes the receipt by atomic rename after startup and API publication succeed. It checks the inputs again before publication. A build failure never authorizes a stale executable.

## When to expect the full pipeline

Workspaces, module replacements, vendoring, custom Go flags or configuration, and unsupported hosts bypass manifest reuse. So do strict API indexing, debug or progress output, and `forj run --timings`. An unsupported embed pattern such as `assets/*/*.txt`, an inaccessible input, or a symlink in a tracked tree can prevent publication. A symlink in an unrelated directory does not add its target to the inventory.

Treat the receipt as local build state. If a cache directory is a symlink, the CLI uses a private temporary build instead. The check assumes a stable installed toolchain and downloaded modules. If a build step reads a new external input, extend the manifest or disable reuse for that configuration. Add a test that changes the input after a successful run.

## Verify a change

From the framework checkout, run the cache tests and the benchmark on macOS or Linux.

```sh
go test -count=1 ./internal/build ./cli ./cmd/forj
go test -run '^$' -bench '^BenchmarkRunManifestHit$' -benchmem ./internal/build
```

The benchmark measures validation and locking for a small fixture. It excludes compilation and child startup. `BenchmarkRunPreflight` measures the slower Go validation path.

From a generated web Project with a configured database, compare two normal launches and the direct executable if `bin/app` is current.

```sh
time forj
time forj route:list
time ./bin/app route:list
```

Check the receipt after the first launch. The second launch should leave it unchanged. Use `forj run --timings route:list` to inspect preparation costs separately. That command deliberately bypasses the manifest.
