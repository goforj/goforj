# Working on GoForj

GoForj is a composable application stack for Go. The `forj` CLI creates projects for CLIs, APIs, and web apps. It generates ordinary Go with explicit dependency wiring, local-first drivers, and support for running HTTP, jobs, and schedules together or separately. A Project can contain multiple independently runnable Apps. First-party libraries work in Go projects on their own.

## Start a fresh session

1. Read the [README](README.md) for the product and [App structure](docs/context/app-structure.md) for the model a generated Project uses.
2. Use the [context index](docs/context/index.md) to select the primary guide for the task. Read adjacent guides when the change crosses a boundary.
3. Check [repository ownership](docs/context/repo-boundaries-and-ownership.md) when a task spans repositories. Verify current behavior in source, templates, and tests before relying on a design proposal.

## Find the source to change

- `cmd/forj/` starts the CLI. `internal/forj/` owns its commands and developer workflows.
- `internal/atlas/` owns agent guidance, MCP tools, and evaluations. Change Atlas and framework conventions together in this module.
- `templates/` and `internal/generate/` own generated project files. Put durable changes there and validate them in a render under `/tmp`. Follow the [render and smoke workflow](docs/context/rendering-and-smoke-workflow.md).
- `internal/scenarios/specs/` owns the executable specs for public scenarios. Edit the spec and regenerate its page. The sibling `goforj-docs` repo owns the public site.
- This repo owns framework integration, project generation, and App runtime policy. Reusable primitives belong in their owning library repos. Keep dependencies explicit and fix required dependency wiring at its source.

## Write and review documentation

When writing or reviewing framework documentation, generated READMEs, scenario prose, or upgrade notes, read [goforj-docs-writing](../goforj-docs/.agents/skills/goforj-docs-writing/SKILL.md) in the sibling `goforj-docs` checkout. That skill points to the `technical-writing` and `unslop` skills in the same checkout. GoForj's documentation rules take precedence. Verify commands, paths, APIs, and examples against the relevant source. Regenerate any affected output and check that a second generation produces no further diff.

## Prepare framework releases

When a change requires existing Projects to migrate, record the steps in [UPGRADING.md](UPGRADING.md). Use `forj --version` to verify the tagged CLI. Review `GoForjConfigVersion` when changing the generated Project layout or configuration contract. See [CLI and scaffold versions](docs/context/rendering-and-smoke-workflow.md#cli-and-scaffold-versions).
