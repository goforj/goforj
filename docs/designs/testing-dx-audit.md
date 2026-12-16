# Testing an App as it grows

December 13, 2026. Local review of framework revision `364eb186` and the local Cache and test continuity fixes. This report follows the [developer experience audit](developer-experience-audit.md#application-testing-rubric). The recommendations below describe future work. This pass adds no public testing API.

## Decision

Keep the same owner test running as a developer adds components. Start with a real request, exercise real routing and application code, and replace external effects at the point where the App constructs the dependency. A developer should be able to inspect the same queue, message sender or cache that handled the request.

The biggest gap is assembly. Queue already records dispatches. Mail already records messages. Storage already builds memory disks. A test author still needs to know where to substitute each dependency and how to get the recorder back. Building a second set of framework fakes would multiply that work.

The local renderer now checks for consumers before retiring a generated helper. Next, use an authenticated request that queues a job as the first complete workflow. This catches an integration mistake that a large catalog of helper methods could miss. A test can inspect a perfectly good fake that the controller never used.

## The Cache regression

I created a Project with CLI, Web API and SQLite. I placed a test in a separate package, `internal/consumer/health_test.go`. The test imports `example.com/mini/internal/testing/app`. This location matters because a test suite that contains only generated tests can lose all its tests and still look green.

| Operation | Baseline | Local fix |
|---|---|---|
| Create an App and call `app.New(t)` | Health request passes | Health request passes |
| Add Cache to the component list | The existing test still passes before rendering | Same |
| Run `forj render` | The renderer deletes the helper. Module resolution fails. | The import resolves and the owner test passes. |
| Construct independent Apps with Cache enabled | No helper left to call | Each App receives a fresh memory store per generated cache name. |
| Select an invalid runtime Cache driver during the test | Cannot reach setup | App assembly, health and readiness pass. |
| Use Cache in a named App alongside a sibling without Cache | The named App lacks a helper | Both generated health tests pass. |

[The component check](../../internal/forj/project_renderer_testkit.go) compares the entire component set with a small allowed set. Previously, enabling Cache made that comparison fail. The renderer retired `app_generated.go`, `health_generated_test.go` and `test_http_wire.go`. The handwritten file survived unchanged, but its import no longer existed. The resulting module download error pointed at the missing local package, far from the cause.

[The Cache generator](../../internal/generate/caches.go) now constructs an isolated manager from the generated store names. It bypasses runtime driver selection. The [test injector](../../templates/wire/test_http_wire.go.tmpl) supplies that manager to the HTTP resources and to providers requesting the manager. The [HTTP providers](../../templates/wire/inject_http.go.tmpl) check the test stores and the default isolated SQLite pool. The production manager keeps its configured drivers.

The memory stores exercise normal reads and writes. They do not prove Redis expiry, distributed locks, serialization across processes, network failure handling or production credentials. Those belong in the Cache driver contracts. The test App does not expose a cache recorder to the caller.

**Cleanup caveat.** Cache v0.8.0 uses a background expiration sweep in its memory driver. The underlying go-cache implementation stops that goroutine via a finalizer. Store contents are independent, but the goroutine can outlive the test until garbage collection. Before claiming deterministic cleanup, measure repeated App creation in one process and evaluate an explicit lifetime hook in Cache. Forcing garbage collection in each App test would penalize the entire suite.

### Reproduce the transition

From the framework checkout, run the regression test. It creates a disposable Project, adds Cache, changes the route provider to consume it, and checks the external test again.

```sh
go test -tags=integration -count=1 ./internal/forj -run '^TestRenderedAppTestkitCacheTransition$'
```

The [transition test](../../internal/forj/app_testkit_integration_test.go) checks two parallel App instances, repeated test runs and the original owner file. The [generator tests](../../internal/generate/caches_test.go) write the same key to the default, sessions and pages stores. They verify independent values and a clean second manager.

The current helper still needs a Web API App. It supports CLI, SQLite, Docker, Metrics and Cache in that composition. Demo examples and other components remain outside the allowlist. Auth, Jobs and Storage still require additional wiring before their Apps can use this helper.

### When a change would remove the helper

The [render preflight](../../internal/forj/project_renderer_testkit.go) checks for existing generated helpers that the requested configuration would retire. If none would disappear, it skips the source scan. Otherwise it reads Go imports across the Project, including build-tagged files and sibling Apps. Inside a retiring package it also checks direct references to `New` and `App`. The generated health test alone does not block retirement. Replacing that file with a handwritten test removes this exemption.

When a dependency exists, the error identifies the App, the reason for removal, the helper and the first source file that depends on it. Restore the previous configuration to keep running the existing tests, or migrate the dependency before retrying. Keep the original assertions. Moving an integration test to an isolated handler test can lose middleware and wiring coverage.

[Regression tests](../../internal/forj/project_renderer_testkit_test.go) compare Project files before and after rejected Jobs, Storage and Auth changes. Named App removal uses the same check. The rendered Project test adds Jobs after Cache, checks the diagnostic and reruns the original test against the unchanged generated code.

This is a source check. It skips hidden and underscore-prefixed paths, vendor trees, node_modules, testdata and symlinks. It cannot detect dependencies in external scripts or arbitrary generated code that has yet to be written. It reports the first blocker. A future render preview could list all affected paths in one pass.

## Where the framework is strong

| Capability | Evidence | What to preserve |
|---|---|---|
| Real HTTP composition | [Wire test assembly](../../templates/wire/test_http_wire.go.tmpl) uses App providers and routes. | A test request exercises middleware, route selection and dependencies in process. |
| Resource lifetime | [Generated App](../../templates/testing/app.go.tmpl) uses the test directory, migrations and cleanup callbacks. | Failure during boot cleans up prior resources. The test never needs a listening port. |
| Browser state | [HTTP client](../../testing/testhttp/client.go) owns cookies and bounds response capture. | Independent clients, local request paths and useful errors that omit sensitive bodies. |
| Project compatibility | [Rendered App tests](../../internal/forj/app_testkit_integration_test.go) exercise named Apps, user-owned clients and a downloaded framework module. | Keep owner helpers usable and test imports out of production binaries. |
| Diagnostics | [HTTP client tests](../../testing/testhttp/client_test.go) exercise invalid requests and assertion failures. | Verify the failure message and ensure secrets stay absent. |

## How to judge a library

Give each applicable check one point. Record a missing check separately from one that does not apply. A string function should not lose points for lacking a fake. Award a runtime point only after running the behavior against the selected version.

| Check | Evidence required |
|---|---|
| Discovery | One executable example shows setup, action and proof using the public package. |
| Isolation | Two concurrent tests can use the same logical name and key independently. |
| Injection | The ordinary consumer accepts the substitute without a global swap. |
| Fidelity | The substitute and a supported driver pass the same relevant contract examples. |
| Failure | A test can trigger a meaningful failure and cancellation without a live service. |
| Observation | The caller can inspect an owned snapshot or a specific result after the action. |
| Assertions | A failed check identifies the operation, expected outcome and observed outcome without secrets. |
| Time | Expiry, retries, schedules and waits can advance deterministically where relevant. |
| Cleanup | Failed setup and early test exit leave no active workers, files or global state. |
| App integration | A generated handler reaches the same substitute the test inspects, including named resources. |

The inventory below is a source review. It identifies working entry points and the next proof to run. It does not assign unearned runtime scores to every driver.

## What a test can prove today

Versioned entries use the [framework dependency catalog](../../internal/coredeps/modules.go) and corresponding source, including separately versioned test modules where noted. A revision identifies a sibling checkout reviewed for its standalone API. It does not imply a generated Project includes that package. Check the rendered Project's module selection before adopting an example.

### HTTP, identity and data

| Surface | Existing entry point | What to verify next |
|---|---|---|
| Framework HTTP | `app.New(t)`, `Get`, `PostJSON`, `RequireStatus` and `RequireJSON`. The response exposes headers, body and truncation. | Exercise custom methods, headers, request cancellation and two independent signed-in clients on the same App. Preserve the 1 MiB response limit and local path checks. |
| Web v0.12.0 | `webtest.NewContext` exercises handlers. `webtest.NewClient` and `Do` exercise HTTP. `NewOpenAPIContract` validates responses. | Run one request against both clients. Compare repeated headers, redirects, malformed JSON and empty bodies. Keep schema checks opt-in. |
| Auth `594a700` | `authtest.ActingAs(r, accountID)` attaches a principal to one request. Account store contracts live under `authgorm/accounttest`. | Show when identity alone is sufficient. Separately log in, reuse the cookie, revoke the session and retry through real middleware. |
| Generated Auth | [Session code](../../templates/internal/auth/session.go.tmpl) owns application session behavior. The current generated test helper excludes Auth. | Assemble the actual SQLite and Cache dependencies first. Prove a second client remains anonymous and a revoked cookie fails. |
| Authz `ccc0245` | A small real catalog supports `Allows`, `Snapshot` and `Explain`. Typed policies compose with `All`, `Any` and `Not`. | Test role assignment, resource ownership and default denial. Exercise `authzhttp.Require` with and without a principal. Verify denied requests produce no effects. |
| Database and SQLite v1.0.0 | Generated setup creates a test database, applies migrations and probes the default pool. | Repeat a unique insert in two Apps. Fail a migration and verify cleanup. Establish a named connection contract before extending readiness to every pool. |
| Schema and migrations | Apply the real generated migrations in a temporary database. | Cover an empty database and an upgrade from a previous fixture with data. Keep dialect-specific constraints in engine tests. ORM design is outside this pass. |
| Validation v0.5.0 | `ValidateContext`, `Errors.Issues` and `FieldCodes` expose structured results. | Compare field paths and codes, including nested lists. Check localized text separately where it is a user-facing contract. |

**HTTP overlap.** The framework client models a browser session across requests. Web also serves people testing an individual handler or a contract. Start by sharing behavior tests. A common request path is worth extracting only if it can preserve cookie handling, redaction, bounds and the existing generated client compatibility path. A caller should be able to send a custom request without losing those guarantees.

**Identity has three separate proofs.** A principal is enough to test a policy. A valid session is necessary to test middleware. A login request is necessary to test credential handling. Give each example a name that states which layer it exercises. A convenience method that injects a principal must never be presented as evidence that login works.

### Jobs, events and time

| Surface | Existing entry point | What to verify next |
|---|---|---|
| Queue v0.7.0 | `queue.NewFake()` records dispatches. `Records` clones jobs. `AssertDispatchedOn`, `AssertDispatchedTimes` and `AssertNothingDispatched` cover routing, count and absence. | Inject this exact instance into a route. Dispatch once and inspect the selected queue. Test execution separately because the fake's registration and worker startup do no work. |
| Events v0.4.1 | `events.NewFake()` and `eventsfake.New().Bus()` offer recording paths. The separate fake exposes records, counts and negative checks. `eventstest` covers drivers. | Document which constructor to use for each consumer interface. Prove publication separately from listener execution and queued handoff. |
| Scheduler v2.4.1 | `JobBuilder.WithNowFunc`, `WithCommandRunner` and `Scheduler.WithPauseStore` give control over time, execution and paused state. | Drive due, paused, overlapping and missed runs without waiting for a ticker. Check the boundary on both sides of a scheduled instant. |
| Workflow `ec4bd40` | `workflowtest.New(t)`, `StartDefinition`, `Travel`, `Advance`, `Signal`, `RequireWait`, `RequireAttempts`, `RequireStatus` and `Result` form a complete example. `CheckStore` covers persistence. | Use its explicit control over execution as the model for other time-dependent libraries. Verify resume after reopening a store separately from in-memory progress. |
| Process `f8ae1a6` | `processtest.Fake` scripts commands and child processes with `Queue`, `Respond`, `QueueStart` and `NewChild`. `AssertRan`, `AssertRanWhere` and `AssertRanInOrder` return a boolean. | Cover a child that exits early, a cancelled wait and an unexpected invocation. Keep real shell execution opt-in. Redact sensitive arguments. |

**Where Queue stands.** Its dispatcher is already a useful standalone test surface. The missing framework behavior is a way to boot the App with that dispatcher, find the same recorder and exercise a worker independently. Adding more variations of dispatch assertions would leave the main problem intact. A retry test needs a running handler, the runtime clock and a controlled failure. A dispatch count alone cannot establish retry behavior.

### Messages and outbound requests

| Surface | Existing entry point | What to verify next |
|---|---|---|
| Mail v0.4.0 | `mailfake.New()`, `SetError`, `Messages`, `Last`, `SentCount` and `Reset`. A configured error returns before a successful message is recorded. | Test a successful send, a failed send and recovery. A zero count alone cannot distinguish an attempt that failed from no attempt. |
| Notification v0.2.0 | `notificationfake.New()` records messages. `NewDispatcher` snapshots requests before returning its scripted response or error. `notificationtest` provides sender and driver checks. | Demonstrate an attempted dispatch that returns an error and a partial channel failure. Assert recipient selection, accepted channels and final delivery separately. |
| HTTP Client v0.4.0 | `httpclienttest.Transport` scripts responses with `Respond` and records requests. | Consume the script, make one extra request and require a local failure. Check cancellation, retries, copied headers and bounded diagnostic output. Never print authorization headers. |
| Search v0.3.0 | `searchfake.New()`, `QueueSearch` and `Calls` support scripted requests. Unscripted searches fail. `searchtest.RunBackend` exercises a backend. | Contrast an empty result with an unexpected query. Exercise indexing and search semantics in backend contracts. |
| Secret `d3768f9` | `secrettest.New(t, values)` supplies a real `secret.Store` interface backed by test values. | Check missing names and lookup errors. Verify a failed assertion cannot leak the supplied value or fall back to a developer's credentials. |

The word **sent** needs a precise definition. A dispatch request can be recorded, accepted, handed to a transport or delivered. Only assert the last stage the test actually observed. An accepted message in a local Mail fake cannot prove receipt by a remote mailbox. This distinction also applies to an emitted event, a scheduled job and a completed workflow.

### Stores, feature decisions and observability

| Surface | Existing entry point | What to verify next |
|---|---|---|
| Cache v0.8.0 | `cache.NewMemory()` provides state. `cachefake.New().Cache()` adds operation checks. `cachetest` v0.8.0 provides `RunStoreContract` and `RunInspectorContract`. | Prefer reading the resulting value. Use `AssertCalled`, `AssertNotCalled` or `AssertTotal` for behavior such as avoiding a second lookup. Protect private key fragments in failures. |
| Storage v0.20.0 | `storagetest` v0.20.1 supplies `Fake(t)`, `FakeWithPrefix` and `FakeManager` with memory storage, plus `RunStorageContractTests`. | Upload through a handler, read back the exact bytes and verify the same path is absent from a second disk. Check cleanup on partial writes with a scripted failure. |
| Feature v0.3.0 | `NewMemory`, `NewMemorySource`, `WithClock`, `WithEventSink` and `Evaluate` support deterministic decisions. | Verify the reason and fallback as well as the value. Cross a time boundary with a fixed subject and inspect the emitted evaluation. |
| Metrics v0.3.0 | `NewRegistry`, `Snapshot` and `Handler` expose local state and the scrape endpoint. | Check a counter delta on a fresh registry, including label selection. Verify a second App starts clean. Compare wire format separately. |
| Lighthouse | The framework owns the runtime connection and App lifecycle. | Capture emitted records locally without a listening server. Test reconnect, duplicate suppression and cleanup separately from websocket integration. |

A memory implementation is often the best default for state. A recorder is useful when an interaction itself matters, such as proving a cached request avoided an external lookup. A driver contract establishes which semantics are portable. Keep those choices visible in examples so an application test does not accidentally claim coverage of a production service.

### Configuration, developer tools and pure functions

| Surface | Existing entry point | What to verify next |
|---|---|---|
| Env v3.0.0 | `WithPrefix`, `Child`, `Load` and `Reload` control configuration scope. | Prefixes still share process state. Keep `t.Setenv` tests serial. Exercise precedence, missing values and reload using isolated input where available. |
| Crypt v2.0.0 | `crypt.New`, `Encrypt` and `Decrypt` accept test key material. | Round-trip a value, change the key and tamper with the ciphertext. Assert failure without printing keys, plaintext or exact randomized output. |
| Console v0.7.0 | `console.New` accepts output streams, color, Unicode and terminal settings. | Capture stdout and stderr separately. Use exact plain output for automation. Reserve terminal captures for cursor movement, narrow widths and interaction. |
| GoDump v1.11.0 | `WithWriter` sends output to a test-owned buffer. | Check deterministic structure, truncation and redaction with synthetic values. Avoid comparing unstable addresses. |
| Strings v3.1.0 and Collection `8c88631` | Ordinary functions and returned values are the test interface. | Use tables, property tests and fuzz inputs for Unicode, empty inputs, ordering and mutation. No recorder needed. |
| Wire `10cee87` | Generate and compile an injector in a disposable module. | Cover missing, ambiguous and retired providers. Run generation twice. Verify failure identifies the consuming provider and production code excludes test-only imports. |
| Atlas | Scenario manifests, generated fixtures and verifiers exercise actual Project changes. | Require one working fixture and one deliberately broken fixture for each testing workflow. A deleted test directory must fail verification. |

## A consistent experience across libraries

### Keep setup small

Start a generated test with the existing API. This is the core of the owner test from the Cache transition, with `app` imported from the Project's `internal/testing/app` package.

```go
// TestHealth checks both the server and its configured test resources.
func TestHealth(t *testing.T) {
    a := app.New(t)
    a.Get("/-/health").RequireStatus(http.StatusOK)
    a.Get("/-/ready").RequireStatus(http.StatusOK)
}
```

This test should remain unchanged as the App grows. A developer who needs more control should be able to supply a typed dependency at construction and retain the same instance for inspection. Keep ordinary applications free of a dependency on a global test registry. Each standalone library should remain usable without generating a Project.

Before picking method names, compare two small prototypes with the same owner test.

| Approach | Advantage | Risk to check |
|---|---|---|
| The test creates a recorder and supplies it to the generated constructor. | The caller knows exactly what is installed and can use the library's existing assertions. | Several dependencies may turn a simple test into assembly code. Check source compatibility for code that passes `app.New` as a function value. |
| The generated App owns its default substitutes and exposes typed handles. | A first test can inspect a recorded effect without knowing the binding protocol. | Generated methods can disappear with a component. A real driver selected by an override may have no recorder. Avoid unsafe type assertions and optional nil handles. |

Start with the explicit recorder prototype. Compare the number of concepts and imports required for the successful and denied paths. Adopt default handles only if the repeated setup justifies them. Do not add both surfaces by default.

### Decide what an assertion means

Existing names have different failure behavior. Queue accepts `testing.TB` but can stop the test on an `Assert` failure. Cache uses `*testing.T` and fatal checks. Web's `AssertStatus` can also stop execution. Process offers boolean checks with a small test interface. Workflow uses `Require` for prerequisites. Renaming all of these would create churn and changing control flow silently could make existing tests unsafe.

For new helpers, use these rules.

1. Use `Require` for prerequisites that must stop the test. Use `Assert` for independent checks that report failure and let the caller continue. Document existing exceptions. Test both the message and whether the next line runs.
2. Mark helper frames with `t.Helper()`. Point the failure at the owner test. Do not call fatal assertions from worker goroutines. Collect the result and assert in the test goroutine.
3. Give callers an ordinary observation API first. A snapshot, count or typed result lets users write checks with the standard library. Add a named assertion when it removes repeated domain logic.
4. Report the operation, resource name, expected outcome and actual count or status. A useful failure reads `expected 1 invoice.created job on billing, observed 0 on billing and 1 on default`. Omit payloads, raw cache keys, addresses, tokens and message bodies by default.
5. Return owned snapshots. Change a returned slice, map, header and byte buffer in a test, then read the history again. Assert it stayed unchanged. Test concurrent readers and writers under the race detector.
6. Make unexpected outbound operations fail locally. An exhausted script should identify the unexpected operation. A fake should never retry through the developer's configured production transport.
7. Control time at the dependency that owns it. Verify immediately before, at and after a deadline. Advance workers deliberately and wait for a specific observed state with a bounded deadline. Avoid sleeps as synchronization.
8. Register cleanup as each resource is acquired. Stop workers before closing their stores. Run cleanup after partial assembly failure, cancellation and failed assertions. Keep cleanup contexts independent of an already cancelled request.

### First workflow to build

Use a small invoicing feature with one authorized user and a second user from another account. Keep an owner test in its own package throughout the work. The following are acceptance cases for a future implementation.

| Case | Action | Required proof |
|---|---|---|
| Signed out | Submit a request without a session. | The route rejects it and the dispatcher stays empty. |
| Wrong account | Use a valid identity that cannot access the invoice. | The policy denies access. The database and queue remain unchanged. |
| Authorized | Submit a valid invoice request. | The response identifies the invoice. One persisted row and one job on the expected queue refer to that same invoice. Mail is still empty. |
| Dispatch fails | Return an error from the dispatcher. | The route follows the application's documented transaction policy. Check persisted state explicitly and ensure no send occurred. |
| Worker succeeds | Run the registered handler for the recorded job. | The intended recipient receives one recorded message. Assert using synthetic recipient data. |
| Worker retries | Fail the first send, advance the retry clock and run the next attempt. | The first attempt records no successful message. The second succeeds once. Verify attempt count independently. |
| Duplicate delivery | Deliver the same job again. | If the feature promises idempotency, prove the successful send count stays at one. |
| Isolation | Run the same cases concurrently with identical logical IDs. | No cookies, records, cache values or database rows cross App instances. |

Split the suite at the dispatch boundary. Keep one end-to-end case with an actual registered handler to catch binding errors. Use focused worker tests for the retry matrix. A fake queue that never starts workers cannot establish that the real handler was registered.

## Delivery order and release checks

| Priority | Work | Exit check |
|---|---|---|
| P0 | Keep test imports valid on each render. | Existing owner tests pass through supported transitions. Unsupported changes stop before writes and identify affected tests. |
| P0 | Make the release fixtures reproducible. | A clean checkout and one with sibling repositories select the intended module paths and versions. An incompatible local replacement produces a direct diagnostic. |
| P1 | Wire Auth and Queue into the same isolated App. | Run signed-out, denied and authorized requests. Deliberately bind the wrong dispatcher and verify the test fails. |
| P1 | Exercise worker and Mail together. | A failed send and a successful retry have distinct evidence. No background worker or outbound connection survives teardown. |
| P1 | Publish a small testing guide per library as behavior is verified. | One executable example each for success, failure and isolation. Include the boundary the fake cannot prove. |
| P2 | Extend the same pattern to Events, Notification, Storage, Search and HTTP Client. | Each example uses the actual dependency consumed by the App and has a negative check. |
| P2 | Cover clock-driven behavior in Scheduler, Workflow, Feature and Cache. | Deadline cases run deterministically and without retries caused by timing variance. |
| P2 | Check assertion quality and driver fidelity. | Failure fixtures point to user code, omit sensitive values and show expected versus actual outcomes. Shared contracts run for applicable drivers. |

### Regression matrix

Run the same owner tests on a fresh render, an unchanged second render, an upgrade and a component removal. Record the test names that ran. A zero exit code from a package with no remaining tests is insufficient.

- Cover a single Web API App with and without SQLite, two Apps with different resource sets, and the largest starter. Distinguish a successful production build from the presence of test helpers.
- Exercise a named store with the same key as the default. Set unusable runtime configuration for the test process. Verify that test assembly stays local and production assembly still honors its driver configuration.
- Compare generated files on a second generation. Build without local replacements and check that the production binary does not acquire test dependencies. Keep one fixture using a legacy owner client.
- Run repeated and parallel tests, plus a race pass on a supported runner. Fail boot midway, cancel a request and assert cleanup. Deliberately remove a binding or route and check the intended test fails.
- Run backend contracts separately against supported services. The ordinary first test should work with no service credentials, Docker daemon or listening TCP port.

### Evidence and limits of this pass

The Cache transition passed through addition, a repeated render and removal. The removal fixture first retired its explicit route dependency, regenerated Wire and removed the obsolete `CACHE_` settings from `.env.testing`. The existing owner-file protection still applies. Removal with arbitrary retained references is outside this result.

An independent two-App render passed twice with Cache enabled only on the named App. Its generated accessor matched the checked-in copy. The generator suite passed both with the Cache `v0.8.0` checkout and directly in the working tree. The [fixture helper](../../internal/generate/test_fixture_helpers_test.go) now checks each sibling module path before installing a replacement. The local Cache checkout declares the older `github.com/goforj/cache` path, so the test uses the pinned `goforj.dev/cache` dependency. The sibling was left untouched.

The library inventory comes from source inspection. This pass did not run every library's driver suite or implement the proposed Auth, Queue or Mail integrations. Use the exit checks above before treating any of those workflows as available.
