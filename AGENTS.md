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

## Keep Atlas guidance current

When a framework change affects the commands an agent should run, the files it should edit, or the API it should call, update the affected Atlas guidance in the same PR. Check the generator or template and a Project rendered under `/tmp`. For library calls, check the version selected by the rendered Project's `go.mod`. Its generated code can differ from the latest framework checkout.

- Edit `internal/atlas/guidelines/` for instructions installed in every Project and `internal/atlas/skills/` for task-specific advice. Edit `internal/atlas/workflows/` when the change affects MCP plans, file ownership, regeneration commands, or documentation references. Search those directories and `internal/atlas/eval/` for the old path, command, or method name.
- If an evaluation exercises the changed behavior, follow its manifest from `internal/atlas/eval/evaluations/` to its executable scenario in `internal/scenarios/specs/` and its verifier. Keep the prompt and checks aligned. Use the generated App's public API and test an observable result. Check that the working scenario passes and a deliberately broken variant fails for the intended reason. See the [evaluation maintainer guide](docs/maintainer/atlas-live-evaluations.md).
- Run `go test ./internal/atlas/...` from the repository root. For documentation changes, set `GOFORJ_DOCS_PATH` to the docs checkout so the section check actually runs. For a changed verifier, run its tagged calibration locally. The commands below check documentation references and the migration verifier.

```sh
GOFORJ_DOCS_PATH=~/code/goforj-docs go test -count=1 -run '^TestWorkflowDocsAgainstCheckout$' ./internal/atlas/workflows
go test -count=1 -tags 'integration verifiercalibration' -run '^TestAddMigrationVerifierCalibration$' ./internal/atlas/eval/prepare
```

Calibration checks the grader. To measure guidance effectiveness, use the [paired live evaluation protocol](docs/maintainer/atlas-live-evaluations.md#treatment-ladder). Give independent Codex sessions the same starting Project and task, hold the model and verifier fixed, and vary the guidance under study. Report paired outcomes, the number of trials, and the tested revision.

## Write and review documentation

When writing or reviewing framework documentation, generated READMEs, scenario prose, or upgrade notes, read [goforj-docs-writing](../goforj-docs/.agents/skills/goforj-docs-writing/SKILL.md) in the sibling `goforj-docs` checkout. That skill points to the `technical-writing` and `unslop` skills in the same checkout. GoForj's documentation rules take precedence. Verify commands, paths, APIs, and examples against the relevant source. Regenerate any affected output and check that a second generation produces no further diff.

## Prepare framework releases

When a change requires existing Projects to migrate, record the steps in [UPGRADING.md](UPGRADING.md). Use `forj --version` to verify the tagged CLI. Review `GoForjConfigVersion` when changing the generated Project layout or configuration contract. See [CLI and scaffold versions](docs/context/rendering-and-smoke-workflow.md#cli-and-scaffold-versions).
