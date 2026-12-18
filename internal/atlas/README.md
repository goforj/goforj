# GoForj Atlas

<p align="center">
  <img src="docs/assets/banner.png" alt="Atlas guides AI coding agents through GoForj scaffolding and App wiring, version-aware docs search, and read-only runtime inspection.">
</p>

<p align="center">
  <a href="https://github.com/goforj/goforj/tags"><img src="https://img.shields.io/github/v/tag/goforj/goforj" alt="GoForj CLI version"></a>
</p>

Atlas guides AI coding agents through GoForj conventions, libraries, and best
practices. It shows agents how to put business behavior in domain packages
under `internal/<domain>` and register and wire changes in the App that owns
them.

Atlas installs reusable skills or agent-native instructions and configures a
Project MCP server and a user-wide router. Agents can look up version-aware docs, inspect the
project's App and resource boundaries, and use read-only diagnostics to check
runtime behavior.

## Quick start

From an existing GoForj project, install the Codex integration and
check that Atlas is configured:

```sh
forj atlas:install --agent codex
forj atlas:doctor
```

After a successful install, the doctor report starts with `Atlas installed: true`.
Start a new session in your agent to load its project guidance and MCP tools.
Use `forj atlas:update` to refresh the material as the project changes.

## What Atlas Provides

Atlas gives local agents a framework-aware view of a GoForj project:

- concise project guidance for Codex, Claude Code, GitHub Copilot, Gemini CLI, and OpenCode
- synchronized skills and agent-native instruction files
- a Project MCP server and a user-wide router for sessions started elsewhere
- app-aware project layout, route, schedule, and command inspection
- version-aware docs search and section reads
- safe database, log, browser, URL, and metrics inspection hooks

## Project Integration

Atlas keeps the selected agents, enabled surfaces, and generated-file ownership
in `.goforj/atlas.json`. Native files such as `AGENTS.md`, `.agents/skills`, and
`.codex/config.toml` are projections written only for the selected agents so the
tools can discover them without manual setup.

### Write and review Go

Project instructions and the Go package design skill ask agents to document packages, types, constants, package-level variables, functions and methods, including unexported declarations. Explain the behavior or constraint a reader needs to understand.

When you enable Project instructions or skills, Atlas installs the [Google Go Style Guide](https://google.github.io/styleguide/go/guide), [Style Decisions](https://google.github.io/styleguide/go/decisions) and [Best Practices](https://google.github.io/styleguide/go/best-practices) in `.goforj/go-style/`. All agents share these files. They can read individual sections offline without MCP. Commit the directory with your agent instructions so new clones have the same reference.

Run `forj atlas:update` to refresh the copy in an Atlas installation. Keep Project-specific rules outside these files. Atlas preserves edits and reports a conflict if a local copy has changed.

To refresh the bundled sources, update the revision and checksums in `scripts/generate-atlas-go-style.py` and run `python3 scripts/generate-atlas-go-style.py` from the framework root.

### Find the right library

Find the **GoForj library conventions** section in your agent's Project instructions. Each entry links to the library documentation and shows a task, an import path or CLI command, a short example and a related skill. Atlas lists modules declared in `go.mod` separately from other libraries you could use.

For example, the [Validation](https://goforj.dev/validation) entry points to `goforj.dev/validation/input` for writable fields and [Web](https://goforj.dev/web) for request binding. Check both APIs from the Project root.

```sh
go doc goforj.dev/validation/input.Define
go doc goforj.dev/web.BindValid
```

For older module paths and local replacements, the guide points to local API checks. Run `forj atlas:update` after changing dependencies to refresh the examples. The index works without MCP and stays in the Project's instructions.

Edit [the library catalog](guidelines/libraries.go) when a public library changes. Run `go test -tags integration ./internal/atlas/guidelines` to compile the examples. Set `GOFORJ_DOCS_PATH` to your docs checkout to check the public catalog and links.

### Find a framework recipe

Look under **Framework task guide** in the Project instructions. For example, to limit requests to a route, read `goforj-http-policies`. It explains where to create the limiter and how to check that one client receives 429 while another can still use the route. The skill works offline. With MCP, ask `workflow-plan` for the task and use `docs-section-pack` to read the relevant sections.

When you add a page to **The Basics** or **Digging Deeper**, update the [framework guides](skills/framework.go) and add a natural-language prompt to [the discovery test](workflows/framework_test.go). Check the navigation, headings and generated instructions against a local docs checkout.

```sh
GOFORJ_DOCS_PATH=~/code/goforj-docs go test -count=1 ./internal/atlas/guidelines ./internal/atlas/workflows
```

### Use OpenCode with Codex

To keep both agents configured, select both in the same installation.

```sh
forj atlas:install --agent opencode --agent codex
opencode mcp list
```

Look for `goforj-atlas` in the connected servers. Atlas registers `forj atlas:mcp` as a [local server](https://opencode.ai/docs/mcp-servers/) in `opencode.json`. It leaves `opencode.jsonc` alone. Both agents use the same `AGENTS.md` and [Project skills](https://opencode.ai/docs/skills/) under `.agents/skills/`. Switching to either agent alone keeps those shared files.

### After cloning

Start Codex in the Project root or use `codex -C /path/to/project`. A session started above the repository can miss its guidance. In that session, ask Codex to read the Project's `AGENTS.md` and relevant `.agents/skills/*/SKILL.md` files directly. Commit the selected guidance and skills so they are available without MCP.

To use the optional Atlas tools, run `forj atlas:doctor` in the Project root. Check the line for your agent. A clone can have all its skills and still report `mcp_config=false` because generated Projects ignore `.codex/`. If the Project enables MCP for Codex, run `forj atlas:update`, then run `forj atlas:doctor` again. Look for `mcp_config=true` and `ready=true`. Start a new Codex session to load the tools. The local instructions and skills work without MCP.

Atlas reads the framework module version from `go.mod` and reports the CLI build separately. The scaffold stamp in `.goforj.yml` tracks configuration compatibility. After a CLI or module upgrade, run `forj atlas:update` and review the generated changes.

A normal update follows the committed selection instead of re-detecting every
agent installed on the machine:

```bash
forj atlas:update
```

Use `forj atlas:update --discover` when the project should deliberately switch
to the preferred locally installed agent. Explicit `--agent` and
`--all-agents` selections remain available for projects that intentionally use
more than one agent. Atlas removes only its owned blocks, MCP entries, and
generated skill files when an agent or surface is deselected.

## Find a Project from another directory

If you start an agent in `~/code/b` and ask it to edit `~/code/a`, it can miss the instructions in `a`. Atlas adds a rule that asks the agent to find the target's `.goforj.yml`, read its instructions and relevant skills before editing, and run framework commands from that Project root. The rule asks the agent to use Atlas MCP only when it serves the target Project.

`forj new`, `forj atlas:install` and `forj atlas:update` maintain this rule for each selected agent. With MCP enabled, these commands also register `goforj-router` in the selected agent's user profile. Use `--no-global` to leave user files unchanged. Existing registrations stay active until you remove them.

| Agent | Default user file | Custom location |
| --- | --- | --- |
| Codex | `~/.codex/AGENTS.md` | `$CODEX_HOME/AGENTS.md` |
| OpenCode | `~/.config/opencode/AGENTS.md` | `$XDG_CONFIG_HOME/opencode/AGENTS.md` |
| Claude Code | `~/.claude/CLAUDE.md` | `$CLAUDE_CONFIG_DIR/CLAUDE.md` |
| Gemini CLI | `~/.gemini/GEMINI.md` | `$GEMINI_CLI_HOME/.gemini/GEMINI.md` |
| GitHub Copilot | `~/.copilot/instructions/goforj-atlas.instructions.md` | `$COPILOT_HOME/instructions/goforj-atlas.instructions.md` for Copilot CLI |

If OpenCode has no global `AGENTS.md`, it can [fall back to Claude instructions](https://opencode.ai/docs/rules/) in `~/.claude/CLAUDE.md`. Atlas leaves that fallback active. If the Claude file already contains the current discovery rule, `forj atlas:doctor --global` reports it as inherited. Otherwise setup warns and skips the global OpenCode file. To share the rule through Claude's default profile, run `forj atlas:install --global --agent claude`.

Keep personal instructions outside the `<!-- goforj-atlas-discovery:start -->` and `<!-- goforj-atlas-discovery:end -->` lines. Atlas replaces the text between them and consolidates duplicate sections. If a marker is missing or nested, Atlas leaves that file alone and reports the problem. A nonempty Codex `AGENTS.override.md` also blocks installation for Codex.

To manage only the user profile from any directory, preview the files for all agents or install for specific agents.

```sh
forj atlas:install --global --all-agents --dry-run
forj atlas:install --global --agent codex --agent claude
forj atlas:doctor --global
```

Look for `current` beside each selected agent, then start a new session. Without an explicit selection, `forj atlas:install --global` uses detected agents and defaults to Codex if none are detected. `forj atlas:update --global` refreshes existing sections. `forj atlas:install --global --remove` removes managed discovery sections and router entries. Use `--no-global` on subsequent Project setup and update commands to keep them absent.

### Use the global router

Start a new agent session. In a trusted Project, use its `goforj-atlas` server. From another directory, the agent can call `project-tools` with the absolute `project_root` of the target Project. The result identifies the selected version and available read-only tools. For example, to inspect a Project at `/work/blog`, call `project-call` with this input.

```json
{"project_root":"/work/blog","tool":"application-info","arguments":{}}
```

The router checks the Project on every call and starts a separate `forj atlas:mcp` process for each Project. It replaces that process when the framework version changes. The agent can switch Projects in the same session. A Project that disables MCP in `.goforj/atlas.json` also disables routed calls.

Run `forj atlas:doctor --global` to check the user files. The router starts as `forj atlas:mcp --router` and requires `forj` on the agent's PATH. Atlas preserves customized entries named `goforj-router`. If you already have a global `opencode.jsonc`, add the local server there manually.

| Client | Default router configuration |
| --- | --- |
| Codex | `~/.codex/config.toml` |
| Claude Code | `~/.claude.json` |
| OpenCode | `~/.config/opencode/opencode.json` |
| Gemini CLI | `~/.gemini/settings.json` |
| Copilot CLI | `~/.copilot/mcp-config.json` |

### How GoForj chooses a version

Run commands from the Project root. App commands, generators and Atlas MCP use the `goforj.dev` requirement in `go.mod`, including a versioned replacement of that same module. The launcher reuses a matching executable or runs `go install` into a private directory under the user cache. The first call for a version needs Go and access to any missing modules. Later calls can use the cached executable offline.

`forj --version` reports the installed launcher. Use that launcher for `forj new`, `forj render` and global setup. Run `forj atlas:update` after changing the framework version. If the target predates routing or cannot be installed, setup reports the fallback and uses the installed guidance with the Project's dependency information. App commands report unavailable versions. Local instructions and skills remain available.

For a local checkout or a fork, use a trusted build explicitly, for example `GOFORJ_TOOLCHAIN=local forj build`. GoForj never selects a binary from a Project's replacement directory.

Edit [discovery.md](guidelines/discovery.md) to change the shared rule. Keep the marker names stable so older installations update in place.

## Safety Model

Atlas starts read-only. It does not expose arbitrary shell execution or
write-capable MCP tools in the MVP.

When source scaffolding is needed, agents should use normal GoForj commands:

```bash
forj billing make:controller billing:invoices
forj marketplace make:job sync-catalog
```

For a Project with a `billing` App and Web API enabled, the controller command
creates `internal/billing/invoices/controller.go`, registers its routes in
`app/billing/routes.go`, and adds its constructor to the App's Wire set in
`app/billing/wire/inject_http_controllers_app.go`.

## Live Agent Evaluation

Atlas evaluates how coding agents work in generated Projects. Run `forj atlas:eval list` to inspect the bundled evaluations. The [maintainer guide](../../docs/maintainer/atlas-live-evaluations.md) explains how to change a scenario and its verifier together. The [benchmark](../../docs/maintainer/atlas-evaluation-benchmark.md) records the evidence for published measurements.

## Development

Atlas ships in the GoForj root module. The evaluation harness uses the exact build under test. From the GoForj repository root, run the package, CLI, and scenario preparation tests together:

```sh
go test ./internal/atlas/...
```

Change built-in skills in `internal/atlas/skills`, agent configuration in `internal/atlas/agents`, and MCP tools in `internal/atlas/mcp`. The CLI and MCP server are the supported interfaces. The Go packages are private to the framework. Keep changes to generated conventions, their guidance, and their verifiers in the same GoForj pull request.

Atlas reads documentation from `GOFORJ_DOCS_PATH` when set. Otherwise it uses a local Git cache of the GoForj docs repository. See the [Atlas guide](https://goforj.dev/developer-tools/atlas) for docs ref selection and installation options.
