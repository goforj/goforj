# Atlas live evaluations

The [Atlas evaluation benchmark](atlas-evaluation-benchmark.md) records the
latest complete per-evaluation comparison, its measurement identity, and any
results that require remeasurement after contract changes.

Live evaluations authenticate the GoForj source identity in their signed `run.json` before starting a provider session. Build an evaluation runner from a checkout with:

```sh
make eval-runner EVAL_RUNNER=/tmp/forj-eval
```

The command requires a clean checkout, exports the selected commit into a private source snapshot, and builds only that snapshot with a full Git revision and explicit clean-state stamp. This prevents concurrent worktree changes from entering a binary attributed to an earlier revision. Use that binary for `atlas:eval` commands when evaluating unpublished changes. Other builds are accepted only when Go build metadata provides an immutable module version or a full revision with an explicit dirty state; incomplete source identities are rejected before a provider session starts.

## Resuming the Work

GoForj ships evaluation commands, prompts, and verifiers under `internal/atlas/eval/`. The `prepare/` package there builds the starting Project and calibrates each verifier. Change the evaluation and its starting Project together in one framework PR. New reports record the same GoForj source identity for the supervisor and framework. Older reports retain their original Atlas module identity.

Read these sources in order before changing the portfolio:

1. `docs/designs/atlas-live-agent-evaluation-design.md` for the normative architecture and trust boundaries.
2. [Codex adapter qualification](../../internal/atlas/docs/codex-adapter-feasibility.md) for the evaluation runner's current evidence limits.
3. [The benchmark](atlas-evaluation-benchmark.md) for the latest completed provider measurement and its exact identity.
4. The current coverage report for promoted behavior and planned gaps:

```sh
forj atlas:eval coverage
forj atlas:eval coverage --format markdown
```

Historical shipping checkpoint, recorded 2026-08-23: Atlas `v0.4.13` points to
`5c9fe023`; GoForj `main` at `d40562ee` selects it and contains the matching
data-resource scenario and verifier calibration. The latest GoForj tag remains
`v0.26.1` and predates that integration. Final release-qualified evidence must
therefore use a later GoForj tag rather than describing `d40562ee` as already
released.

At the `d40562ee` checkpoint, using Atlas `v0.4.13`, the catalog maps 41 of 57 named capabilities. Sixteen gaps remain planned deliberately. Run the coverage command for the current count rather than copying this checkpoint into another document. Do not infer coverage from the number of scenarios or evaluation manifests, and do not close a gap with a verifier that merely searches for source tokens.

## Program Operating Model

The benchmark measures whether a fresh agent can turn a natural request into a correct, maintainable GoForj application. The resulting application is the primary result. Generator use, skill use, MCP calls, and agent explanations are attribution evidence; none can turn broken application behavior into a pass.

GoForj owns the product surfaces the agent must understand and the Projects used to measure them:

- `AGENTS.md` establishes durable framework rules even when no optional integration is installed;
- native skills teach focused workflows and judgment that would overwhelm baseline instructions;
- Atlas MCP supplies contextual discovery and inspection when the agent needs more than static guidance;
- generators and commands create code and update protected registration points;
- generated conventions, diagnostics, documentation, and inspection commands help the agent recover when the first action is incomplete; and
- scenario Projects provide realistic starting states without leaking the expected solution.

Prefer application-shaped evaluations that cross related surfaces. A scenario should prove the user-visible outcome, important framework boundaries, and any workflow whose use materially protects registration or generated code. Do not add shallow tests simply to increase the evaluation count. Keep unsupported behavior visible as a planned capability until an economical verifier can observe it.

When a run fails, classify the smallest responsible surface before changing anything: guidance, skill, MCP discovery, command or generator behavior, generated code, framework diagnostics, documentation, framework API, or verifier. Improve that surface and rerun the adjacent treatment comparison that can attribute the effect. This prevents every agent failure from becoming more prompt text.

Use the evaluation program at three cadences:

| Cadence | Evidence | Purpose |
| --- | --- | --- |
| Pull request | Fast deterministic runner, verifier unit, and rendered-Project checks | Reject framework regressions without provider cost. |
| Evaluation-surface pull request | Golden, alternate, mutant, and hidden behavior calibration | Reject contract and harness regressions where those checks provide direct value. |
| Provider smoke | Fresh sessions over the smallest release-critical tier | Detect tool-discovery and agent-behavior regressions early. |
| Release benchmark | Repeated paired trials over the promoted portfolio | Publish reliability, per-capability outcomes, failure classes, and treatment attribution. |

Pull requests that change Atlas, scenarios, templates, the generator, make commands, the schema DSL, or the calibration workflow run the seven [framework convention checks](#framework-conventions) against generated Projects. Start the `verifier calibration` workflow manually to run all 24 shards. The ordinary framework integration profile deliberately excludes these exhaustive fixture permutations:

```sh
forj test:integration framework --framework-profile=verifiercalibration --shard=1/24
```

Fixture calibration proves that reviewed examples are classified correctly. Provider smoke and release benchmarks remain the evidence that an agent can discover and complete the task.

A report should preserve the denominator and show more than one aggregate percentage. Retain per-evaluation results, capability coverage, failure taxonomy, exact Atlas, GoForj, model, agent, catalog, and backend identities, plus the backend's trust limitations. If corrected contracts or new evaluations have not been rerun, mark them unmeasured rather than carrying an old pass forward.

## Treatment Ladder

The guidance profiles isolate different parts of the developer experience:

| Profile | `AGENTS.md` | Recommended skills | Atlas MCP |
| --- | :---: | :---: | :---: |
| `none` | — | — | — |
| `agents` | yes | — | — |
| `agents-skills` | yes | yes | — |
| `atlas` | yes | yes | yes |

The published scorecard includes all four profiles for the 32 evaluations promoted at its recorded revision. Atlas `v0.4.13` and GoForj `d40562ee` add `create-data-resource` as a thirty-third promoted evaluation. One fresh `atlas`-profile attempt passed its outcome checks, but it was not a treatment comparison and its temporary artifacts were not retained. Keep it outside the published matrix until a rerun retains authenticated evidence. Use adjacent comparisons when a new measurement is intended to attribute a change to one guidance surface:

```sh
/tmp/forj-eval atlas:eval suite core \
  --tier smoke \
  --control agents \
  --treatment agents-skills \
  --workers 4 \
  --trials 1 \
  --model gpt-5.6-sol \
  --credential /secure/path/to/auth.json \
  --artifacts /secure/path/to/evaluation-artifacts \
  --artifact-key /secure/path/to/evaluation-artifact.key
```

Run `none` against `atlas` only to measure the combined experience. The CLI prints the number of provider sessions, maximum wall time, and scratch estimate before it loads provider authority; review those values before continuing. The current matrix is a coverage-complete diagnostic snapshot assembled from exact revision cohorts and targeted reruns. It is not a confidence interval or a claim that one attempt predicts future reliability.

## Framework Conventions

Use `--tier conventions` to check commands, migrations, validated writes, schema-derived models and repositories, relationships, provider wiring, and a publishing App. The publishing task asks an agent to save posts from the terminal and list them over HTTP. The verifier runs the command and reads the saved titles through the App against the same SQLite database.

The `add-migration/v4` verifier starts with an existing SQLite invoice. It checks the default status on old and new rows, uniqueness of labels within each invoice, cascading deletion, and preservation of the original invoice on rollback. The prompt leaves the implementation open. The source checks require the corresponding schema DSL calls and reject SQL in this migration because the DSL covers every requested operation. Earlier results for the column-only task do not measure this contract.

To compare offline guidance with Atlas MCP, use the [treatment ladder](#treatment-ladder) command with `--tier conventions --control agents-skills --treatment atlas`. One trial starts 14 fresh Codex sessions. Use a disposable credential and a separate artifact key. The local backend runs agent code without isolation. CI only runs calibration against maintained examples and deliberately broken variants. It needs no provider credentials.

Read the paired counts on standard error after `suite` or `compare` finishes. Each row counts trials where both profiles passed a check, only the control passed, only the treatment passed, both failed, or a comparison was unavailable. Unpaired trials include skipped checks, ineligible evidence, interrupted sessions and pairs the supervisor rejected. The `diagnostic-completed` row counts pairs that finished verification and passed the supervisor’s comparison checks. Inspect individual checks to see what the applications did. The JSON results on standard output and the retained attempt reports contain the details.

Quality checks do not change the application outcome. `new-go-doc-comments` looks for comments starting with the declaration name on functions, methods, types, constants and package variables in new production Go files. It skips tests and files with a Go generated-code header. `invoice-validation-api` looks for `web.BindValid` in `Controller.Store` with inline `input.Define` rules or a direct binding in the same file. A helper in another file can escape this syntax check. The HTTP probe tests whether the endpoint accepts valid requests and returns the expected errors.

## Fresh application trials

Use this experiment to check whether a fresh Codex session can build a complete App from a released CLI. Choose an assignment by the behavior you want to exercise. Neither prompt names generators, schema APIs or Wire providers.

- [Taskboard](../../internal/atlas/eval/testdata/applications/taskboard/prompt.md) covers a shared workspace, CSV imports, authenticated HTTP, background reminders and an hourly schedule.
- [Inventory](../../internal/atlas/eval/testdata/applications/inventory/prompt.md) covers a SQLite CLI with stock receipts, transfers, movement history and retry-safe commands.

Run in a disposable environment with Go, a published `forj` on PATH, Codex, and the normal Project build tools. The scripts execute candidate code and share writable build caches. Use disposable provider access and keep the working directory private. This experiment runs outside the signed evaluation runner. Keep its results separate from the promoted benchmark.

From the framework root, prepare one clean Project and four independent copies.

```sh
lab=internal/atlas/eval/testdata/applications
scenario=taskboard  # or inventory
root=$(bash "$lab/prepare.sh" "$scenario")
cat "$root/version"
```

| Case | Launch directory | Guidance |
| --- | --- | --- |
| `offline-inside` | Project root | Global discovery, Project instructions and skills |
| `offline-outside` | Empty sibling | Same offline guidance |
| `atlas-inside` | Project root | Offline guidance, Project MCP and global router |
| `atlas-outside` | Empty sibling | Same Atlas configuration, with the global router available from the sibling |

Here, offline means the agent has no configured Atlas MCP server. Codex still needs provider access. Each case has its own `agent/.codex` directory. Provision disposable Codex access for each profile without changing the generated instructions or MCP settings. Keep credentials outside the Project and never include profiles or raw logs in a report.

Choose the exact model in `MODEL`. Start each case once. A complete trial uses four provider sessions.

```sh
for name in offline-inside offline-outside atlas-inside atlas-outside; do
  bash "$lab/run.sh" "$root/$name" "$MODEL"
done
```

Review each session's `log` for tool calls, then grade the submitted Projects in a disposable environment. The grader builds a copy and selects the probe by module name. Each probe uses an isolated SQLite database. Run each submission’s own tests separately on another copy.

```sh
for name in offline-inside offline-outside atlas-inside atlas-outside; do
  echo "$name"
  bash "$lab/grade.sh" "$root/$name/project"
done
```

`TestAtlasTaskboard` checks unauthorized requests, registration, empty results, rejection of invalid CSV without partial writes, duplicate imports, same-named projects on different teams, task completion, and reminder state across two runs. The local log driver records captures without payloads. Review the submitted sender code and tests for the task title. Compare `project` with `original` for migration DSL use, model generation, dependency wiring, hourly registration, and job dispatch. A passing probe does not demonstrate that an hour elapsed or that an external notification arrived.

`TestAtlasInventory` migrates a fresh database and invokes the compiled App in a new process for every command. It checks JSON ordering, zero balances, invalid quantities, insufficient stock, conflicting references, and retries after both failed and successful movements. Inspect the migration and repository code for separate history storage and a transaction around each movement. Sequential calls do not test concurrent writers or failure halfway through a transaction.

Record the CLI, Codex and model versions, case, observed MCP use, failures and unmeasured behavior. Repeat preparation for each new trial. Revoke disposable access and remove the trial directory when finished.

### First trial on v0.56.0

With GoForj v0.56.0 (`090b073e`), Codex CLI 0.177.4 and `gpt-6.3-astra` at medium reasoning effort, one session per case passed the probe and its own App tests. All four sessions consulted Project instructions and skills, used the migration DSL for all three tables and wired dependencies through the App. The Atlas session inside the Project called the Project MCP server. The Atlas session outside called the global router. Neither offline session made MCP calls.

The probe rejected the empty scaffold at the first protected route and caught a modified submission that failed to persist completion. A single run per case shows that each path worked once. It cannot establish a success rate or measure the benefit of MCP.

## Adding an Evaluation

Prefer one realistic task that crosses related surfaces over several narrow tests. The retry-safe report job is the reference shape: it measures typed generator use, an ID-only payload, retry and timeout policy, current-state repository lookup, deterministic storage, event follow-up registration, and cancellation in one coherent workflow.

1. Add or extend the reviewed target Project in `internal/scenarios/specs/`.
2. Add the natural prompt and manifest under `internal/atlas/eval/evaluations/` without revealing the expected generator invocation.
3. Map the evaluation to named capabilities in `internal/atlas/eval/coverage.yaml`.
4. Add structural contracts only for durable framework and application boundaries.
5. Add a supervisor-owned behavior probe when the outcome cannot be established from compilation and registration.
6. Calibrate the golden Project and at least one compiling semantic mutant in `internal/atlas/eval/prepare/preparer_integration_test.go`.
7. Run at least one fresh provider attempt after deterministic calibration. A golden Project proves the verifier accepts reviewed code; it does not prove an agent can discover the workflow.
8. Run all relevant modules with `GOWORK=off`, using the GoForj revision that contains both the scenario and its verifier.

Render scenario Projects only under `/tmp`. Keep unrelated worktree files out of commits, and validate the root, `integration`, and `tools/renderwarm` modules independently when their dependency boundary is affected.

## What Remains

The highest-value next implementation is the authoritative container or VM backend and its negative isolation suite. It must keep signing authority and sibling trials outside the candidate boundary, capture commands through a supervisor-owned stream, enforce command and process limits online, and prove cleanup. Until that exists, local results remain diagnostic and unavailable trusted command, isolation, and cleanup evidence must remain ineligible.

After that trust boundary exists, the next paid measurement should answer a specific adjacent-treatment question with repeated paired trials, beginning with the smoke tier. Do not pay for another complete matrix merely to replace stochastic failures with green cells. Publish a new scorecard only when its protocol, denominator, retained authenticated artifacts, and revision identities are explicit. The newly promoted `create-data-resource` evaluation also needs retained evidence before it joins that scorecard.

Some capability gaps require new infrastructure rather than more source contracts. Browser-observed frontend loading and flicker, deployment rollback, graceful multi-runtime shutdown, and production driver swaps should remain planned until their verifier can observe the real behavior economically and deterministically.

## Incident notification boundary

The `incident-notification` scenario prepares notification v0.1.0 and an incident data/sender boundary before the candidate starts. It enables the framework notification component, compiles webhook support and primary/secondary named accessors, then requires a registered manager-injected feature provider. Dependency installation and real transport provisioning are outside the task. The golden injects primary and fallback senders into its service; no runtime credentials, destinations, or provider calls are configured.

`TestIncidentNotificationVerifierCalibration` accepts the reviewed target and rejects a compiling service that discards its message while returning success. The Atlas supervisor owns recording senders that check message data, caller context, primary acceptance, classified fallback and secondary rejection, uncertain acceptance, transient errors, throttling, and cancellation. Library composition and regression-test quality are reported separately from behavior. A local HTTP probe executes the configured provider through generated accessors, including an accepted request whose response connection is lost. Calibration also rejects a compiling provider that retains an unused primary accessor call while actually selecting the default sender. A passing synchronous send means handling or acceptance, never proof of recipient receipt. This deterministic calibration does not add a live model result to the benchmark.
