# GoForj developer experience audit

**My biggest takeaway is that GoForj already has most of the primitives it needs to deliver an exceptional developer experience. The biggest opportunity is making those primitives work together naturally.**

We have excellent foundations in explicit dependency injection, typed resources, local-first drivers, application generation, observability, and standalone libraries. The friction appears when developers move between these systems.

I would spend the next development cycle making ordinary application development feel effortless before introducing more architectural capabilities.

The original audit covered framework `97acdeb0`, sibling libraries and documentation. The [release-readiness pass](#19-release-readiness-by-category) uses framework `02277d3e5df4` and includes [Queue](#queue-field-notes). ORM remains out of scope. I changed no framework or library code.

---

# 1. Executive scorecard

Across 18 categories I graded 204 criteria. **Three findings would block release for me.** Repeating an event generator lost an edit, previewing event creation wrote a file, and adding Cache removed an imported test helper without listing that removal in the plan.

Start with the [release decisions](#release-decisions) for priorities, estimated effort and acceptance criteria. Each area links to the checks behind its score. The new rubrics replace the earlier estimates. A change in score here does not imply the product changed. The [test setup](#test-setup-and-limits) distinguishes generated behavior, library tests and source inspection.

| Area | Score | Passed | Highest priority | Effort |
|---|---:|---:|---|---|
| [Getting started](#getting-started-rubric) | 8/10 | 8/10 | P1 | S |
| [CLI ergonomics](#11a-cli-ergonomics) | 5.4/10 | 13/24 | P0 | M |
| [Code generation](#code-generation-rubric) | 6/10 | 6/10 | P0 | M |
| [HTTP development](#http-development-rubric) | 8/10 | 8/10 | P1 | M |
| [Request validation](#request-validation-rubric) | 8/10 | 8/10 | P1 | M |
| [Application testing](#application-testing-rubric) | 6/10 | 6/10 | P0 | L |
| [Authentication](#authentication-rubric) | 9/10 | 9/10 | P1 | M |
| [Authorization integration](#authorization-integration-rubric) | 4/10 | 4/10 | P1 | L |
| [Configuration](#configuration-rubric) | 8/10 | 8/10 | P1 | S |
| [Resource management](#resource-management-rubric) | 8/10 | 8/10 | P2 | M |
| [Dependency injection](#dependency-injection-rubric) | 8/10 | 8/10 | P1 | M |
| [Error messages](#error-messages-rubric) | 7/10 | 7/10 | P1 | M |
| [Local development](#local-development-rubric) | 8/10 | 8/10 | P1 | M |
| [Observability](#observability-rubric) | 8/10 | 8/10 | P2 | M |
| [Documentation](#documentation-rubric) | 8/10 | 8/10 | P1 | M |
| [Framework upgrades](#framework-upgrades-rubric) | 8/10 | 8/10 | P0 | L |
| [Standalone library ergonomics](#standalone-library-ergonomics-rubric) | 9/10 | 9/10 | P2 | S |
| [Queue integration](#queue-integration-rubric) | 8.5/10 | 17/20 | P1 | S |

## The 10 biggest opportunities

| Rank | Opportunity | Impact | Effort |
|---:|---|---|---|
| 1 | A comprehensive application testing experience | Exceptional | Large |
| 2 | Safe, predictable, intelligent generators | Exceptional | Medium |
| 3 | Actionable error messages throughout the stack | Exceptional | Medium |
| 4 | Seamless Auth and Authz integration | Exceptional | Large |
| 5 | Resource discovery and configuration diagnostics | Very high | Medium |
| 6 | First-class request validation conventions | Very high | Medium |
| 7 | A coherent library testing and fake ecosystem | Very high | Medium |
| 8 | Reduce dependency injection friction | Very high | Medium |
| 9 | Make framework upgrades predictable | High | Large |
| 10 | Ensure documentation matches generated applications | High | Medium |

---

# 2. Application testing is the biggest opportunity

This is where I think GoForj has the most room to distinguish itself within the Go ecosystem.

Writing tests against a real application should be one of the easiest things to do in GoForj.

## What we already have

There are some excellent foundations:

- Generated in-process HTTP applications.
- Isolated SQLite databases.
- Automatic test migrations.
- Resource cleanup tied to `testing.TB`.
- An in-memory HTTP client.
- Cookie handling.
- Bounded response capture.
- Standalone Web testing helpers.
- Individual library fakes.

The problem is availability and consistency.

### Finding: The application test harness disappears as applications grow

[project_renderer_testkit.go](https://github.com/goforj/goforj/blob/97acdeb0/internal/forj/project_renderer_testkit.go) currently limits the generated application test harness to a narrow component combination.

| Component | Supported by generated test harness |
|---|---|
| CLI | Yes |
| HTTP API | Yes |
| SQLite | Yes |
| Docker | Yes |
| Metrics | Yes |
| Authentication | No |
| Cache | No |
| Storage | No |
| Mail | No |
| Events | No |
| Notifications | No |
| Search | No |
| Feature flags | No |
| Scheduler | No |
| Web UI | No |

More importantly, when an application becomes ineligible, the renderer removes its generated test harness files.

A developer can start with working application tests, enable Cache or Auth, rerender, and lose the generated package their tests import.

**That is a serious developer experience cliff.**

## What I would aim for

Every HTTP application should support this experience regardless of its enabled components.

Proposed API:

```go
func TestCreatePost(t *testing.T) {
    app := apptest.New(t)

    app.PostJSON("/api/v1/posts", map[string]any{
        "title": "Hello World",
    }).RequireStatus(http.StatusCreated)
}
```

With authentication:

```go
func TestCreatePost(t *testing.T) {
    app := apptest.New(t)

    user := app.Users.Create(t)

    app.ActingAs(user).
        PostJSON("/api/v1/posts", map[string]any{
            "title": "Hello World",
        }).
        RequireCreated()
}
```

With authorization:

```go
func TestDeletePost(t *testing.T) {
    app := apptest.New(t)

    app.Delete("/api/v1/posts/42").
        RequireUnauthorized()

    app.ActingAs(reader).
        Delete("/api/v1/posts/42").
        RequireForbidden()

    app.ActingAs(owner).
        Delete("/api/v1/posts/42").
        RequireNoContent()
}
```

These examples are proposals. The exact user fixture API needs design work.

### Recommended test defaults

| Resource | Default test behavior |
|---|---|
| Database | Isolated database appropriate to the test |
| Cache | Memory |
| Storage | Isolated temporary disk |
| Mail | Recording transport |
| Notifications | Recording sender |
| Events | Local bus with recording support |
| Search | In-memory index |
| Feature flags | In-memory definitions |
| HTTP clients | Explicit stubs or local test servers |
| Scheduler | Manual execution |
| Workflow | Memory store and controlled execution |
| Authentication | Isolated accounts and sessions |
| External network | Disabled unless explicitly requested |

Real provider integration testing should remain available explicitly.

The important architectural constraint is per-test isolation. Tests should be able to run concurrently without competing over process-wide environment variables or package-level globals.

## A second problem: We have two HTTP testing experiences

The framework has `testing/testhttp`. The Web library has `webtest`.

| Capability | Framework testhttp | Web webtest |
|---|---|---|
| GET | Yes | Yes |
| POST JSON | Yes | Yes |
| Custom request | No public method | `Do` |
| Status assertion | `RequireStatus` | `AssertStatus` |
| JSON decoding | `RequireJSON` | `DecodeJSON` |
| Cookie persistence | Yes | No |
| Bounded response capture | Yes | No |
| Raw response recorder | No | Yes |
| Automatic application assembly | Through generated harness | No |

Both implementations have useful semantics worth preserving.

I would establish a shared vocabulary and make the framework client a richer application-level experience built around reusable HTTP testing primitives.

The target should include:

```go
app.Get(...)
app.PostJSON(...)
app.PutJSON(...)
app.PatchJSON(...)
app.Delete(...)
app.Do(...)
```

And:

```go
response.RequireOK()
response.RequireCreated()
response.RequireNoContent()
response.RequireUnauthorized()
response.RequireForbidden()
response.RequireNotFound()
response.RequireValidationError("email")
response.RequireJSON(&result)
response.RequireJSONPath("data.id", 42)
response.RequireHeader("Location", "/posts/42")
```

I would avoid turning this into an enormous assertion framework. Prioritize the assertions that remove repeated HTTP-specific work.

**Recommendation: Make comprehensive application testing a dedicated flagship initiative.**

---

# 3. Generators should inspire absolute confidence

GoForj's generators are a tremendous advantage. They also have permission to modify application-owned code, which makes predictability especially important.

## Finding: Repeated generation can overwrite application work

For example, the event generator writes the generated file using `os.WriteFile`.

Similar patterns exist across other generators and shared generation helpers.

Relevant source:

- [Event generator](https://github.com/goforj/goforj/blob/97acdeb0/makecmd/make_event_cmd.go)
- [Schedule generator](https://github.com/goforj/goforj/blob/97acdeb0/makecmd/make_schedule_cmd.go)
- [Shared generation helpers](https://github.com/goforj/goforj/blob/97acdeb0/makecmd/generator_helpers.go)

Consider this workflow.

```bash
forj make:event billing:invoice-paid
```

A developer implements their event, then accidentally repeats the command.

That should never silently destroy their changes.

### Proposed behavior

```text
  Event already exists

  internal/billing/invoice_paid_event.go

  The file contains application-owned code.

  Use --open to edit it.
  Use --force to replace it.
```

Ideally, generators should distinguish between:

- A missing file.
- An unchanged scaffold.
- An application-owned file with edits.
- A missing registration for an existing file.
- An existing registration pointing to different code.
- A conflicting destination.
- An incomplete previous generation.

## Finding: `--dry-run` is inconsistent

Nine maker commands expose a dry-run flag. The controller command explicitly rejects creation previews today. Several others accept the flag and can proceed with creation.

My preferred long-term solution is to support actual previews for creation and removal.

```bash
forj make:controller billing:invoices --dry-run
```

Proposed output:

```text
  Create controller

  + internal/billing/invoices/controller.go
  ~ app/routes.go
  ~ app/wire/inject_http_app.go

  Routes
    GET /api/v1/billing/invoices

  1 file created · 2 files updated
  No files written
```

Then:

```bash
forj make:controller billing:invoices --diff
```

Show the exact proposed changes.

The framework already has a good precedent with `forj render --plan` and resource migration previews.

## Finding: Multi-file generation can leave partial changes

Several generators write the implementation first, then update wiring or registration.

If a later step fails, the developer may have a partially completed operation.

### Proposed generator lifecycle

1. Resolve the target App and package.
2. Inspect existing files and registrations.
3. Build the complete proposed change set.
4. Validate destinations and Go syntax.
5. Display the plan when requested.
6. Apply the changes.
7. Verify the resulting wiring.
8. Report precisely what changed.

Any rollback should be limited to changes made by that invocation and protect concurrent developer edits.

## Generator flags worth standardizing

| Flag | Purpose |
|---|---|
| `--dry-run` | Preview changes |
| `--diff` | Show exact source changes |
| `--force` | Explicitly replace eligible scaffolding |
| `--open` | Open the generated implementation |
| `--no-open` | Override automatic editor behavior |
| `--remove` | Remove the generated implementation and wiring |
| `--json` | Structured results for tooling |
| `--no-interaction` | Deterministic CI and agent execution |

Only expose flags that make sense for the particular generator.

## Additional makers worth considering

| Command | Value |
|---|---|
| `make:service` | Generate a service constructor and register its provider |
| `make:request` | Generate a validated request definition |
| `make:policy` | Generate an authorization policy |
| `make:test` | Generate a test using the appropriate application boundary |
| `make:middleware` | Generate application middleware |
| `make:notification` | Generate a reusable notification definition |
| `make:feature` | Generate a named feature definition |
| `make:listener` | Potential discoverability alias for existing subscriber behavior |

I'd prioritize `make:service`, `make:request`, and `make:policy`. Avoid introducing a generator for every trivial Go file.

---

# 4. Make errors teach the developer how to recover

This is probably the highest-return medium-sized initiative.

GoForj already understands a remarkable amount about the developer's application:

- Enabled components.
- Current App.
- Generated package locations.
- Wire provider sets.
- Named resources.
- Environment contracts.
- Existing commands.
- Route declarations.
- Framework version.
- Application layout.

That information should make framework errors considerably more helpful than raw underlying tool output.

## Finding: Atlas has diagnostic capabilities that the CLI could use

The framework already contains `DiagnoseWire` in [Atlas workflows](https://github.com/goforj/goforj/blob/97acdeb0/internal/atlas/workflows/workflows.go).

It classifies problems including missing providers, duplicate providers, and type mismatches.

The normal [build pipeline](https://github.com/goforj/goforj/blob/97acdeb0/internal/build/pipeline.go) primarily prints the underlying Wire diagnostic after its retry handling.

There is an opportunity to share diagnostic knowledge between human-facing tools and Atlas without introducing Atlas dependencies into the base CLI.

### Proposed Wire error

```text
  Cannot construct users.Controller

  Missing dependency
    *users.Service

  Required by
    users.NewController
    internal/users/controller.go:18

  Suggested fix
    Register users.NewService in:
    app/wire/inject_services_app.go

  Run forj build to verify the change.
```

The complete original diagnostic should remain accessible.

### Proposed environment error

```text
  Redis cache driver is unavailable

  CACHE_DRIVER=redis
  CACHE_SUPPORTED_DRIVERS=memory,file

  Add redis to CACHE_SUPPORTED_DRIVERS
  and rebuild the application.

  forj build
```

### Proposed routing error

```text
  Duplicate route

  GET /api/v1/users/:id

  Already registered by
    users.Controller.Show

  Also registered by
    accounts.Controller.Show

  Check app/routes.go for duplicate mounts.
```

### Proposed component-aware command error

```text
  make:subscriber is unavailable

  The billing App does not have Events enabled.

  Enable Events in .goforj.yml and run:
    forj render
```

## A common diagnostic model

Internally, I would explore something small.

```go
type Diagnostic struct {
    Code       string
    Message    string
    Location   string
    Cause      error
    Suggestions []string
}
```

That could support consistent output across:

- `forj build`
- `forj generate`
- `forj render`
- `forj dev`
- Make commands
- Atlas MCP
- Lighthouse
- CI JSON output

It should preserve underlying errors and support `errors.Is` and `errors.As`.

Avoid suggesting a fix when the framework cannot establish it confidently.

**The ideal outcome is that a developer rarely needs to paste a framework error into a search engine.**

---

# 5. Authentication and authorization need to feel connected

We have invested heavily in both libraries. The framework integration has substantial unrealized potential.

## Current state

The generated authentication service provides:

```go
auth.CurrentUser(r)
```

And:

```go
authService.RequireAuth
```

Generated App routes use:

```go
protected := api.With(authService.RequireAuth)

protected.Mount(helloController.Routes())
```

The standalone Auth library has context principals. The Authz library has typed rules, role and permission catalogs, policies, and HTTP enforcement.

These are all good building blocks.

The missing piece is a straightforward path from an authenticated generated App to an authorized business operation.

## Finding: New controllers default to public routing

The controller generator's [defaultMountDestination](https://github.com/goforj/goforj/blob/97acdeb0/makecmd/controller_mounts.go) deliberately selects the unprotected API group.

Meanwhile, an auth-enabled starter places its Hello controller in the protected group.

That creates a subtle inconsistency in the developer's mental model.

### Recommendation

Preserve compatibility with existing controller generation. Make exposure explicit.

```bash
forj make:controller invoices --protected
```

```bash
forj make:controller catalog --public
```

Output:

```text
  Controller created

  internal/invoices/controller.go

  GET /api/v1/invoices
  Access    Authenticated
  Group     protected
```

If the App has no authentication component, `--protected` should explain what is missing.

## Proposed policy workflow

```bash
forj make:policy invoices
```

```go
type InvoicePolicy struct{}

func (p InvoicePolicy) Update(
    user *auth.User,
    invoice *Invoice,
) bool {
    return user.ID == invoice.OwnerID
}
```

At the service boundary:

```go
if err := s.canUpdate.Require(ctx, invoice); err != nil {
    return err
}
```

At the route boundary, a proposed adapter could support:

```go
admin := protected.With(
    permissions.Require(ManageUsers),
)

admin.Mount(usersController.Routes())
```

The existing typed Authz rule model should remain the foundation.

## The identity problem

The generated authentication service currently attaches the authenticated user to the web context. The standalone Auth library stores an authenticated principal in `context.Context`.

That distinction matters when a developer moves authorization checks from controllers into ordinary services.

I would prioritize establishing a consistent authenticated principal across:

- Request middleware.
- Controllers.
- Domain services.
- Authz policy evaluation.
- Application tests.
- Audit records.

Keep the application-owned user model separate from the reusable principal contract.

## Testing should complete the picture

During the previous pass, a standalone protected-route exercise successfully demonstrated the desired sequence.

| Request | Expected |
|---|---:|
| Guest | 401 |
| Signed-in user without permission | 403 |
| Authorized owner | 204 |

The framework should make this an ordinary test to write.

---

# 6. Configuration should explain itself

Env v3 has already improved scalar retrieval substantially.

```go
workers := env.Get("WORKERS", 4)
enabled := env.Get("FEATURE_ENABLED", true)
timeout := env.Get("HTTP_TIMEOUT", 5*time.Second)
```

I would leave that API largely alone.

The next opportunity is helping developers understand which configuration actually took effect.

## Finding: Configuration has several legitimate layers

A developer may be dealing with:

- Process environment variables.
- Local environment files.
- Framework defaults.
- Named resource overrides.
- App-specific overrides.
- Compiled driver capabilities.
- Runtime driver selection.
- Generated accessors.

The system already contains validation and resolution logic. The challenge is making it inspectable.

### Proposed experience

```bash
forj env:explain CACHE_DRIVER
```

```text
  CACHE_DRIVER

  Effective value    redis
  Source             .env.local
  App                app
  Compiled drivers   memory, redis

  Resolution
    .env             memory
    .env.local       redis
```

For a secret:

```bash
forj env:explain DATABASE_PASSWORD
```

```text
  DATABASE_PASSWORD

  Status    Configured
  Source    Process environment
  Value     Redacted
```

This should default to redaction for sensitive values and avoid emitting raw credentials into diagnostics or JSON.

## Distinguish missing values from invalid values

Env's fallback behavior is convenient, but it can conceal mistakes.

```go
timeout := env.Get("HTTP_TIMEOUT", 30*time.Second)
```

If the environment contains:

```dotenv
HTTP_TIMEOUT=30seconds
```

The developer may not realize the fallback was used.

The strict getters should remain available. Framework-managed configuration could additionally report invalid known values during development.

```text
  Invalid HTTP_TIMEOUT

  Expected a Go duration such as 30s or 2m.
  Using the configured fallback of 30s.
```

That is primarily a framework configuration concern. I would avoid making every standalone `env.Get` call log warnings.

---

# 7. Named resources need a unified discovery experience

This is another major opportunity because GoForj already has a strong architecture for named resources.

The distinction between supported drivers and active drivers is valuable, especially for dependency management.

The growing number of resource families makes discoverability increasingly important.

## Current challenge

A developer may need to understand:

```dotenv
CACHE_SUPPORTED_DRIVERS=memory,redis
CACHE_DRIVER=memory
CACHE_SESSIONS_DRIVER=redis
```

Then determine:

- Which accessors were generated?
- Which App uses this resource?
- Which driver is active?
- Which configuration keys apply?
- Does the binary actually include the driver?
- Is the resource connected?
- Do I need to rebuild?

### Proposed command

```bash
forj resources:list
```

```text
  Resource       Name        Driver    Status
  ───────────────────────────────────────────
  Database       default     sqlite    Ready
  Cache          default     memory    Ready
  Cache          sessions    redis     Ready
  Storage        default     local     Ready
  Storage        uploads     s3        Ready
  Mail           default     log       Ready
  Events         default     inproc    Ready
  Search         default     memory    Ready
  Feature        default     file      Ready
```

```bash
forj resources:show cache sessions
```

```text
  Cache · sessions

  Package     internal/resources/caches
  Driver      redis
  Source      CACHE_SESSIONS_DRIVER
  Accessor    caches.Sessions()

  Supported   memory, redis
```

The command should distinguish static configuration inspection from explicit connectivity checks. Listing resources should not unexpectedly connect to production services.

## Improve `forj about`

The generated About report already includes substantial runtime information.

However, its resource sections have not kept pace with the newer Feature, Search, and Notification integrations.

There is also a concrete detail worth addressing in the [About template](https://github.com/goforj/goforj/blob/97acdeb0/templates/internal/runtime/about.go.tmpl). Its Wire-generated presence check references the default `app/wire/wire_gen.go` path, which deserves correction for named Apps.

I'd use one underlying resource inventory for:

- `forj about`
- Resource inspection commands.
- Lighthouse's resource views.
- Atlas.
- Readiness diagnostics.

## Resource API consistency

The generators currently expose domain-specific combinations of:

```go
manager.Default()
manager.Named(name)
manager.Index(name)
manager.Instances()
manager.Names()
manager.Warnings()
```

Cache, Mail, Events, and Notifications have broadly comparable named-resource behavior. Search, Feature, and Storage have different shapes.

Some differences are appropriate. A search index and a storage disk are different things.

The consistency I would prioritize is:

- Predictable default resource access.
- Typed generated accessors for known resources.
- A consistent way to discover configured names.
- Explicit missing-resource behavior.
- Consistent ownership and shutdown semantics.
- Clear handling of optional resources.

Avoid a universal resource interface that erases useful domain types.

---

# 8. Request validation should feel like a framework feature

We already have `validation/input` and `web.BindValid`.

That puts us in a very good position.

The issue is that ordinary application development still encourages substantial manual request plumbing in some examples and generated handlers.

## Current experience

Developers may write variations of:

```go
var request CreatePostRequest

if err := r.Bind(&request); err != nil {
    return r.JSON(http.StatusBadRequest, ...)
}

input, fields := request.input()

if len(fields) > 0 {
    return r.JSON(http.StatusUnprocessableEntity, ...)
}
```

Then handle body limits, malformed JSON, normalization, and error formatting repeatedly.

## Desired experience

The existing Web integration already supports a concise pattern.

```go
func (c *Controller) Store(r web.Context) error {
    input, err := web.BindValid(r, CreatePostInput)
    if err != nil {
        return err
    }

    post, err := c.posts.Create(r.Context(), input)
    if err != nil {
        return err
    }

    return r.JSON(http.StatusCreated, post)
}
```

The current binder already recognizes important categories including malformed requests, body-size failures, and field validation failures.

### What I would add

```bash
forj make:request posts:create
```

Generate:

```text
internal/posts/create_request.go
internal/posts/create_request_test.go
```

The request definition should make it obvious:

- Which fields may be written.
- Which fields are required.
- Which fields are optional.
- Where normalization occurs.
- How field-level error codes are returned.
- How omitted values differ from explicit zero values.

## One consistent validation response

```json
{
  "error": "validation_failed",
  "fields": {
    "email": "invalid_format",
    "password": "too_short"
  }
}
```

Existing applications should retain their response contracts. A consistent default for new applications is the opportunity.

## Frontend integration

The React and Vue starters should consume this same validation contract.

Developers should be able to submit a form, receive validation feedback, and render field errors without building a custom error adapter for every endpoint.

I would defer live validation until the basic submission workflow is polished, particularly around partial input, authorization, and side effects.

---

# 9. Provide a consistent testing ecosystem across libraries

We have many good individual solutions.

The opportunity is making them feel related.

## Existing capabilities

| Library | Existing capability |
|---|---|
| Auth | `authtest.ActingAs` |
| Authz | Typed rule and policy evaluation |
| Cache | `cachefake`, memory stores |
| Storage | `storagetest.Fake(t)` |
| Events | Fake bus implementations |
| Notification | Recording and fake implementations |
| Feature | Memory definitions and sources |
| Search | Memory-backed provider options |
| Workflow | Memory store and execution test facilities |
| Web | `webtest` |

Developers currently need to learn the individual library's testing vocabulary.

### Proposed common experience

Illustrative APIs:

```go
disk := storagetest.Fake(t)
cache := cachetest.Fake(t)
mail := mailtest.Fake(t)
events := eventstest.Fake(t)
```

Then domain-specific assertions:

```go
disk.RequireExists("avatars/42.png")

mail.RequireSentTo("ada@example.com")

events.RequirePublished("users.created")

notifications.RequireSent("welcome")
```

I would preserve existing public APIs and introduce consistency incrementally. Renaming every existing fake package would impose unnecessary migration costs.

## Framework-level integration is where this becomes powerful

```go
func TestRegistration(t *testing.T) {
    app := apptest.New(t)

    app.PostJSON("/api/v1/register", registration).
        RequireCreated()

    app.Mail.RequireSentTo(registration.Email)
    app.Events.RequirePublished("users.created")
}
```

The generated framework should expose the same underlying reusable testing primitives that standalone consumers use.

A developer who learns the framework should already know how to test the library independently.

---

# 10. Reduce dependency injection friction without losing explicit Go

I would absolutely preserve Wire and explicit constructors.

That is a genuine strength of GoForj.

The friction comes from knowing where to register things and how to recover when the graph is incomplete.

## Current workflow

Adding a service often involves:

1. Create a service type.
2. Create a constructor.
3. Find the appropriate application provider file.
4. Import its package.
5. Add the constructor to the provider set.
6. Update the consumer's constructor.
7. Rebuild.
8. Interpret any Wire errors.

Most individual steps are reasonable. Together, they interrupt the developer's momentum.

## Proposed service generator

```bash
forj make:service billing:invoices
```

```text
  Service created

  + internal/billing/invoices_service.go
  ~ app/wire/inject_services_app.go

  Available for injection
    *billing.InvoicesService
```

Generated implementation:

```go
package billing

type InvoicesService struct{}

func NewInvoicesService() *InvoicesService {
    return &InvoicesService{}
}
```

From there, the developer adds dependencies and business logic explicitly.

## Dependency inspection

A useful diagnostic command could be:

```bash
forj wire:explain users.Controller
```

```text
  users.Controller
  ├── users.Service
  │   ├── users.Repository
  │   │   └── database.Connections
  │   └── events.Manager
  └── logger.AppLogger
```

The framework already understands many aspects of these locations and ownership rules through Atlas.

I would investigate sharing that knowledge before building a new graph implementation.

## What I would avoid

- Reflection-based automatic dependency resolution.
- Package-level service locators.
- Hidden global application state.
- Automatic registration of every exported constructor.
- Injecting a generic application container into domain services.

These would erode some of GoForj's strongest properties.

---

# 11. Local development should be relentlessly optimized

We have already made meaningful progress here.

Recent work includes:

- Separating heavyweight CLI functionality.
- Avoiding unnecessary frontend embedding.
- Improving CLI development workflows.
- Overlapping frontend preparation and Compose startup.
- Allowing optional Compose services to start asynchronously.
- Reducing Lighthouse reconnect noise.

There are still important opportunities.

## Finding: Root help can trigger application builds

The CLI currently builds missing application binaries to compose application-specific help.

That means a seemingly harmless command:

```bash
forj --help
```

Can cause compilation and dependency-related activity.

There is a second problem. The existing help collector has a 1.5-second timeout and can silently omit App help when a child process fails or times out.

During the previous implementation pass, one integration run lost the application commands. A diagnostic rerun measured a first launch at 1.23 seconds and subsequent launches around 10 milliseconds. The exact cause of the initial failure was not captured.

### My preferred long-term direction

Generate or cache a command inventory during normal generation and build operations.

Root help could use that inventory without requiring a build.

```text
  Application commands

  make:controller
  make:command
  make:schedule
  route:list
  migrate
  ...
```

When the inventory is missing or stale, the CLI should explain how to refresh it or use an appropriate bounded fallback.

## Developer feedback budgets

I would establish explicit performance targets for frequent operations.

These are proposed targets, not current measurements.

| Operation | Target |
|---|---:|
| `forj --version` | < 25 ms |
| `forj --help`, warm | < 100 ms |
| Command discovery | < 100 ms |
| Cached API index | < 100 ms |
| Unchanged generation | < 250 ms |
| Simple maker operation | < 500 ms before required compilation |
| Warm Go edit to application ready | < 1 second |
| Frontend-only edit | No Go rebuild |
| No-op watch event | No build |

Measure median, p95, and cold versus warm behavior separately.

## Disk and build cache management

We just observed a shared Go cache containing approximately 140 GiB including isolated benchmark caches.

That is partly a consequence of unusually intensive concurrent agent activity, so I would avoid treating it as representative of every GoForj user.

However, GoForj should make its own development artifacts inspectable.

```bash
forj clean --dry-run
```

```text
  Project build artifacts     1.4 GB
  API index cache             8.2 MB
  Generated frontend builds   42 MB
  Temporary development data  320 MB
```

A cleanup command should restrict itself to known framework-owned artifacts. Shared Go caches, running apps, application data, and arbitrary developer files should remain outside its default scope.

---

# 11A. CLI ergonomics

**A developer should be able to ask what they can run, preview what will change, and trust both answers.** In a fresh Project, asking for help built the App. After I added a command, the CLI could run its help before it could list the command. A generator also accepted a preview flag and wrote a file. I'd fix those three interactions first.

## How I scored the CLI

The original 7/10 was a qualitative estimate. I revised it to **5.4/10** after running the checks below. Each row gets one point per passing check (✓ for pass, ✗ for fail), for 13 out of 24. The choice of checks and the 100 ms responsiveness target are judgment calls. The remaining areas now have separate rubrics in [section 19](#19-release-readiness-by-category). The order of work below reflects the consequences of a failure, so an unexpected write takes priority over missing completion.

| Dimension | First criterion | Second criterion | Points |
|---|---|---|---:|
| Discovery | ✓ root help groups commands | ✗ root help points to the render preview | 1 |
| Help conventions | ✓ `-h` matches `--help` | ✗ `help build` opens build help | 1 |
| Interactive setup | ✓ the name suggests a module path | ✓ cancelling leaves no files | 2 |
| Terminal output | ✗ controller help fits 80 columns | ✗ piped route output honors `NO_COLOR` | 0 |
| Error recovery | ✓ a missing name gets a usable example | ✗ `buid` suggests `build` inside and outside a Project | 1 |
| Responsiveness | ✓ warm root help takes under 100 ms | ✗ warm controller help takes under 100 ms | 1 |
| Progress | ✓ creation gives next steps | ✓ build timings identify individual stages | 2 |
| Automation | ✓ Project metadata parses as versioned JSON | ✓ invalid commands fail with diagnostics on stderr | 2 |
| Shell completion | ✗ `completion zsh` works | ✗ `completion bash` works | 0 |
| Multiple Apps | ✓ shared commands are grouped | ✓ examples preserve the selected App | 2 |
| Framework and App commands | ✓ both accept `<command> --help` | ✗ root help lists a newly registered command immediately | 1 |
| Side effects | ✗ first help leaves the Project unchanged | ✗ a generator preview leaves files unchanged | 0 |

## What I tested

I built `cmd/forj` from framework `02277d3e5df4` on macOS with CGO disabled. This follow-up used a later checkout than the original audit. I created a disposable Project under `/tmp`, then added a second App with fewer components. Here is the setup from the temporary directory.

```sh
forj new --no-interaction --name Ledger --path "$PWD/ledger" \
  --module example.com/ledger \
  --components cli,web_api,cache,database_sqlite,events,scheduler --atlas skip
cd ledger
```

I measured first help before adding `admin` with `forj make:app admin --components web-api`. The generated App selected `goforj.dev v0.47.1`. I also tested a separate copy with that module replaced by the framework checkout. The event write, route colors and missing Events diagnostic reproduced there. The timings below describe the original generated Project. They don't establish how every released CLI and App version behaves together.

## 1. Make previews safe to try

In Ledger, I ran this against a package with no existing `paid_event.go`.

```text
$ forj make:event billing:paid --dry-run
✔ generated event internal/billing/paid_event.go
```

The process exited successfully and created a 329-byte Go file. The flag description limits previews to removal. A developer who knows the flag from another generator can reasonably expect it to prevent writes. The parser accepts the combination, so reading the help afterward is the only clue that the command ignored the request.

I'd reject the unsupported combination before creating directories, updating wiring or opening an editor. A proposed diagnostic for the current feature set is

```text
✖ make:event only supports --dry-run with --remove.
  To create the event, run forj make:event billing:paid
```

Don't suggest removal to someone trying to create a file. If creation previews become available, show the paths and wiring changes the real command would make. Test each generator independently with a missing destination, an existing file and removal. Compare file contents and directory entries before and after. This reproduction establishes a bug in `make:event`. It doesn't establish that every generator has it.

## 2. Give help and execution the same view of an App

The first two lines of help in Ledger were

```text
$ forj --help
· App binary not found; running forj build
GoForj CLI
```

That request wrote a 73,796,370-byte `bin/app`, a readiness marker, build cache entries, an API index and OpenAPI files under `build/` and `cmd/app/`. Adding `admin` triggered another build on the next root help request.

The opposite problem appears when the binary already exists. I added a command to the default App after building both Apps.

```text
$ forj make:command audit:ping
✔ Generated command file: internal/audit/ping_cmd.go
✔ Injected into app/wire/inject_cmd_app.go: audit.NewPingCmd
✔ Injected into Commands: AuditPingCmd
```

`forj --help` had no entry for `audit:ping`. Direct help already worked.

```text
$ forj audit:ping --help
Ping command
```

After `forj build`, the root listing included this line.

```text
  audit:ping           Ping command
```

[CLI dispatch](../../cli/run.go) explains the mismatch. Root help probes built Apps, while delegated commands can run from source. A missing binary triggers a build. A stale binary can give a convincing but incomplete answer. A failed probe or one that exceeds the 1.5 second timeout can also leave commands out.

I'd make framework help available immediately. Let each App publish its command metadata during generation or an explicit build. Include the App identity, command names, summaries, flags, examples and enough information to detect stale registrations. Refresh the affected App when a generator changes its wiring. Handwritten commands and older Apps still need a fallback. When freshness can't be established, label the listing as partial and show the exact refresh command for that App. Keep direct dispatch available.

A useful regression test starts with no binaries, adds a command, lists it, renames it by hand, then breaks compilation in the second App. The healthy App's help should remain usable throughout. No help request should change the working tree or silently present stale results as complete.

## 3. Measure the wait at the prompt

I timed subprocesses with a monotonic clock and captured both output streams. Go's caches were warm. A missing App binary is a first-use measurement for that Project, not a clean Go toolchain benchmark. Repeated results are medians. Single observations are marked separately.

| Command and state | Elapsed | Runs |
|---|---:|---:|
| `forj --version` outside a Project | 10.6 ms | 7 |
| `forj --help` outside a Project | 10.6 ms | 7 |
| `forj --help` before the first App build | 3,522 ms | 1 |
| `forj --help` with one built App | 21.9 ms | 7 |
| `forj --help` with a new unbuilt second App | 2,322 ms | 1 |
| `forj --help` with both Apps built | 22.2 ms | 3 |
| `forj make:controller --help` with the App built | 1,892 ms | 3 |
| `forj route:list` | 1,919 ms | 1 |
| `forj project:describe --json` | 12.7 ms | 1 |
| `forj dev:status --json` | 12.7 ms | 1 |
| `forj render --plan --json` with two Apps | 254 ms | 1 |

The largest repeatable wait here is asking how to use a generator. A developer can read root help, pick a command and wait nearly two seconds just to see its flags. I'd serve those flags and examples from the same metadata as root help. Keep commands that need live application state in a separate performance category.

Track first use, warm use and the first invocation after an edit separately. Measure one and several Apps, record the Go version and cache state, and collect enough samples to report a median and p95 before setting CI thresholds. For help, start with a local target of 100 ms and zero builds. Keep a deterministic check for unexpected builds even on slow CI runners.

The 22 ms result describes a stable Project. During the command registration experiment, individual root help calls took 197 ms before rebuilding and 632 ms afterward. Direct help for the new command took 2.67 seconds. I used the stable runs for the warm score. The variation is a reason to include edit cycles in the benchmark.

## 4. Help people find the command they need

Outside a Project, root help listed 29 commands in eight groups. Inside Ledger it grew from 40 lines to 77. The grouping works well once you know the vocabulary. The description `New project command` gives a first-time user little reason to pick `new`. I'd put one short example for creating a Project near the top outside a Project. Inside one, lead with running the current App, finding its routes and generating a controller when those commands are available.

Two useful capabilities are easy to miss. The [renderer](../../internal/forj/project_renderer_cmd.go) and [development status command](../../internal/forj/dev_status_cmd.go) are hidden. Both `forj render --plan --json` and `forj dev:status --json` worked in Ledger. Decide which operations are supported for developers before promising them in help. If the renderer stays internal, expose the supported way to preview changes from the relevant public command.

```text
$ forj help build
✖ unexpected argument help
```

Outside a Project, `forj build --help` worked. I'd let `help build` reach the same page and preserve the selected App for `help admin make:controller`. Keep existing colon-separated names and flags working. A single example in root help can teach the distinction between an App selector and a command namespace.

Neither `forj completion zsh` nor `forj completion bash` was recognized. I'd start with opt-in scripts that complete framework commands and flags outside a Project. Inside one, offer App names, then the commands valid for the selected App. Use only local metadata when someone presses Tab. An unavailable App should never cause a build, a network call or a shell configuration edit during completion.

## 5. Keep the App in the error message

The strongest error in the sample already shows how this should work.

```text
$ forj admin make:controller
✖ expected "<name>"
  example: forj admin make:controller users
```

The example preserves `admin`. The same command's help also included `forj admin make:controller reports`. Root help separated commands available in all Apps from those specific to Ledger's default App. Keep both behaviors.

The same typo produced different advice depending on the working directory.

| Where | Command | stderr | Exit |
|---|---|---|---:|
| Outside a Project | `forj buid` | `✖ unexpected argument buid, did you mean "build"?` | 1 |
| Ledger | `forj buid` | `✖ unexpected argument buid` | 80 |
| Ledger | `forj make:controllr users` | `✖ unexpected argument make:controllr, did you mean "make:controller"?` | 80 |
| Ledger | `forj admn route:list` | `✖ unexpected argument admn` | 80 |
| Ledger | `forj admin make:event billing:sent` | `✖ unexpected argument make:event` | 80 |

The last command is spelled correctly. Ledger's default App includes Events and `admin` doesn't. A useful proposed response is

```text
✖ The admin App does not have Events enabled.
  make:event is available in the default App.
  Run forj admin --help to see commands available in admin.
```

Only give that explanation when the component selection confirms it. If the App failed to load, say so. Never redirect a write to a different App automatically. For typos, rank matches across framework commands, App names and the selected App's commands before giving up. Preserve child exit codes and document which failures originate in the launcher.

## 6. Make interactive setup and unattended setup equally clear

In an 80 by 24 terminal, the wizard offered a Project name, derived `example.com/ledger` after I entered `Ledger`, and displayed navigation keys on the module step. Ctrl+C on the first step exited with status 0 and left the directory empty. These are useful defaults to keep.

With no controlling terminal, plain `forj new` failed with

```text
✖ run project wizard: bubbletea: error opening TTY: bubbletea: could not open TTY: open /dev/tty: device not configured
```

I'd show the unattended invocation from the setup above and point to `forj new --schema`. An automation author should be able to get from a failed invocation to a valid command without knowing the wizard library. Explicit unattended mode already gave useful validation, including `--path is required with --no-interaction` and `unknown component: weeb_api`. Add the nearest supported component name when the match is clear.

## 7. Make output readable in a terminal and in a file

Three lines of captured controller help exceeded 80 characters. The longest was 114. Build help reached 96 and root help reached 90. These are plain output lengths, not measurements of how every terminal wraps. Wrap descriptions under their own column, keep examples copyable and check narrow terminals with long App names.

Piped `forj route:list` contained 231 escape characters. Setting `NO_COLOR=1` left the count unchanged. Captured root and controller help were plain. I'd apply the same output rules to framework commands and generated Apps. Test stdout and stderr separately, including the case where only stdout is redirected. Keep progress on stderr and leave redirected data free of animation and styling.

A warm `forj build` succeeded silently. An excerpt from `forj build --timings` shows what developers can already learn.

```text
forj build generate: 13ms (no changes)
forj build wire: 19ms
forj build build:api-index: 12ms (app app, unchanged, 1 operation, 0 schemas, 0 diagnostics)
forj build go build: 365ms
```

Keep quiet builds for scripts. In a terminal, a brief completion line could identify the App, elapsed time and output path. Print the command once above the timing breakdown so the repeated `forj build build:` prefix doesn't obscure the stage name. Creation already gives next steps. Apply that convention when a build needs follow-up action.

## 8. Build on the machine-readable commands already present

I could parse the output of `forj new --schema`, `forj project:describe --json`, `forj dev:status --json` and `forj render --plan --json`. By contrast, `forj route:list --json` returned `✖ unknown flag --json` with exit 80. Route discovery would be a good next candidate because scripts currently have to interpret a styled table.

One correction to the resource proposal earlier in this report is that **GoForj already has a resource discovery contract**. In the checkout-backed App, `forj resources:describe --json` returned a default database entry even though Ledger also had Cache enabled. The [resource command template](../../templates/internal/cmd/resources_cmd.go.tmpl) covers database and storage resources for operator tooling. It exposes configuration key names and omits secret values.

Start the proposed human-readable resource views from those identifiers. Keep operator consumers working when adding other resource kinds. Distinguish declared configuration from live health so listing resources doesn't require connecting to every provider. Test scripts against parsed JSON, with progress enabled and with an unavailable App, to catch accidental output on stdout.

## Recommended order and acceptance checks

| Order | Change | What proves it works |
|---|---|---|
| 1 | Enforce preview semantics | Unsupported combinations fail before any write. Supported previews leave the tree unchanged and match the subsequent operation. |
| 2 | Align discovery and dispatch | Fresh help performs zero builds. A new command appears in the right App. Stale or failed discovery is visible and isolated. |
| 3 | Improve recovery | A typo gets the same useful suggestion across directories. Missing components and unavailable Apps get distinct guidance. Unattended setup offers a working example. |
| 4 | Standardize output | Help fits a narrow terminal, redirected tables are plain, and JSON parses without stripping progress. Existing exit codes remain intact. |
| 5 | Reuse command metadata | Bash and Zsh completion and both help forms agree with execution. Repeated help stays within the proposed budget during ordinary edits. |

I'd rerun the same checks in a CLI-only Project, a single web App and a mixed Project with a deliberately broken sibling before calling this complete. The most important test is a normal development loop. Create a command, discover it, inspect its flags, run it, edit it and repeat without an unexplained build or a stale answer.

---

# 12. Framework upgrades should become a signature experience

GoForj generates code that developers own. That creates an unavoidable challenge as the framework evolves.

The existing upgrade system already includes promising capabilities.

```bash
forj render --plan
```

```bash
forj render --plan --json
```

And renderer comparison options.

I would consolidate these into a highly discoverable upgrade experience.

## Proposed workflow

```bash
forj upgrade --plan
```

```text
  GoForj upgrade

  Current      v0.47.12
  Target       v0.48.1

  Safe updates                     14
  New generated files               3
  Application-owned files           2
  Manual migrations                 1
  Dependency updates                6

  Review required
    app/routes.go
    app/wire/inject_services_app.go
```

Then:

```bash
forj upgrade --diff
```

And eventually:

```bash
forj upgrade --apply
```

This should build on the existing renderer snapshot protocol.

## The ownership contract

Every generated file should have a clear classification.

| Classification | Expected behavior |
|---|---|
| Framework-managed | Safely regenerated |
| Application-owned | Preserved after creation |
| Shared registration | Targeted structural changes |
| Derived artifact | Recreated from its authoritative source |
| Legacy application-owned | Preserved with migration guidance |
| Conflict | Explicit review |

The mature version of this experience should:

- Identify the original framework baseline where possible.
- Compare against the new target.
- Preserve application changes.
- Highlight manual migrations.
- Explain dependency changes.
- Report minimum Go version changes separately.
- Verify generation and compilation.
- Support machine-readable plans.

This could become one of the strongest reasons to choose GoForj over maintaining an internal starter repository.

---

# 13. Documentation needs stronger executable guarantees

The documentation is extensive. The next improvement is ensuring that following a guide produces the expected result against a current generated application.

## Concrete finding: Inconsistent Go import paths

I found 15 older GitHub-style import references across eight guides in the docs repository's `origin/main` snapshot.

Affected areas include:

- Cookies.
- Notifications.
- Rate limiting.
- Request validation.
- WebSockets.
- Saving photos.
- Storage patterns.
- HTTP tests.

For example, guides contain:

```go
import "github.com/goforj/web"
```

The current framework selects:

```go
import "goforj.dev/web"
```

The docs content-quality configuration also contains an example pinned to the historical Web module and v0.6.5.

That means an example may pass its historical dependency check while being incompatible with the module identity used in a newly generated App.

Auth and Authz currently retain their GitHub module paths, so this needs a module-aware audit.

## Concrete finding: Route composition examples have drifted

Some guides still refer to:

```go
protectedRoutes
```

Or construct route groups directly.

Current generated applications use:

```go
var routes web.RouteMap

api := routes.Group("/api/v1")
protected := api.With(authService.RequireAuth)

protected.Mount(usersController.Routes())
```

Both styles may be valid Web APIs, but a developer following instructions to edit an existing generated file needs to see the structure that actually exists.

## Concrete finding: Testing discoverability

The framework already has a generated application testing harness, yet the main HTTP testing guide focuses on constructing adapters and request recorders manually.

Manual testing is useful for demonstrating middleware, malformed bodies, and low-level behavior.

The shortest supported application testing path should appear first.

## My recommended documentation quality system

For every important framework workflow:

1. Render a fresh App.
2. Apply the documented changes.
3. Compile it.
4. Exercise the behavior.
5. Verify the expected result.
6. Confirm the relevant imports and package locations.
7. Repeat against the next framework release.

The framework already has executable scenarios and Atlas evaluation infrastructure. Those are excellent foundations for this.

Priority workflows:

- Create a first route.
- Add a service.
- Validate a request.
- Protect a route.
- Authorize a business operation.
- Store a file.
- Cache a result.
- Send an email.
- Publish an event.
- Write an application test.
- Add a second App.
- Upgrade an existing Project.

---

# 14. Observability and Lighthouse

Lighthouse gives GoForj a substantial advantage. I would concentrate the next phase on making it more useful during ordinary development.

## The biggest opportunity is actionability

A developer looking at a failed request should be able to understand:

- Which route handled it.
- Which controller executed.
- Which middleware ran.
- Why the response failed.
- Which resources were accessed.
- What SQL ran.
- Which downstream HTTP calls occurred.
- Which events were emitted.
- Where the relevant source code lives.

Much of the underlying telemetry already exists.

### Proposed request detail

```text
POST /api/v1/posts                         422 · 3.4ms

Controller
  posts.Controller.Store
  internal/posts/controller.go:42

Middleware
  RequestID
  Authenticate
  BodyLimit

Validation
  title       required
  category    invalid_category

Resources
  Database    0 queries
  Cache       0 operations
```

Credentials, sensitive request bodies, authentication tokens, and private fields must remain redacted.

## Configuration visibility

The same resource inventory proposed earlier should power Lighthouse.

## Error deduplication

The Lighthouse reconnect issue was a good example of a broader principle.

The framework should distinguish between:

- Expected lifecycle transitions.
- Recoverable transient failures.
- Persistent failures.
- Application errors.
- Framework configuration errors.

Repeated operational noise should be aggregated with meaningful counts and recovery information.

Avoid blanket suppression of authentication errors or generic HTTP 4xx responses.

---

# 15. Standalone library opportunities

I would approach the library ecosystem through consistency of experience while preserving domain-specific APIs.

This is a prioritization review of the exposed surfaces and integration points, rather than an exhaustive correctness review of every driver.

| Library | Biggest remaining DX opportunity |
|---|---|
| **Web** | Consistent HTTP testing, validation adoption, and error assertions |
| **Env** | Configuration provenance and invalid-value diagnostics in the framework |
| **Auth** | Principal propagation, application test identities, and session test helpers |
| **Authz** | Generated App integration, policy scaffolding, and practical authorization examples |
| **Cache** | Fake discoverability, resource inspection, and backend capability explanations |
| **Storage** | Make common upload, download, and test workflows immediately discoverable |
| **Events** | Consistent fake and publication assertions |
| **Mail** | Recording transport and readable delivery assertions |
| **Notification** | Consistency with Mail testing and delivery diagnostics |
| **Feature** | Test overrides and visibility into why a flag evaluated a particular way |
| **Search** | Clear index provisioning, schema mismatch diagnostics, and local testing |
| **HTTP Client** | Discoverable request assertions, recording, and deterministic failure tests |
| **Scheduler** | Controlled time, direct execution, and explanations of upcoming runs |
| **Queue** | Explain how to refresh named queue configuration after creation. See the [driver checks](#queue-field-notes). |
| **Workflow** | Testing and debugging complete executions, retries, and cancellation |
| **Validation** | First-class framework conventions and frontend error contracts |
| **Console** | Shared diagnostics, error presentation, and machine-readable results |
| **Crypt** | Key configuration diagnostics and rotation verification |
| **Wire** | Human-facing dependency explanations integrated into the CLI |

## What consistency should actually mean

Every library should answer these questions quickly:

1. How do I construct it?
2. What is the smallest useful operation?
3. How do I configure it?
4. How do I handle errors?
5. How do I test it?
6. How do I observe it?
7. Who owns shutdown?
8. How do I switch drivers?
9. What behavior changes across drivers?

I would establish this as an ecosystem-wide review checklist.

---

# 16. What I would deliberately avoid

There are several attractive ideas that I think would make GoForj worse if pursued indiscriminately.

### Global facades

```go
Cache.Get(...)
Auth.User(...)
Mail.Send(...)
```

They are convenient in small examples, but make dependencies and resource ownership less obvious.

Keep ordinary Go constructors and explicit dependencies.

### More configuration abstractions

Env v3 is already pleasantly small.

Adding multiple configuration builders, container lookups, and alternate retrieval methods would undermine that progress.

### Automatically creating infrastructure

A failed Redis connection should not silently cause production to use memory storage.

Keep local defaults explicit and production failures actionable.

### Premature API expansion

The previous query-helper measurements showed approximately 0.6 microseconds for two typed scalar reads in a small query.

There is little justification for introducing request-wide caching complexity based on that measurement.

### Generating everything

A generator should remove repetitive structural work. Developers should still write ordinary Go when the implementation is straightforward.

### A universal manager abstraction

Cache stores, storage disks, feature evaluators, mailers, and search indexes have meaningful differences. Preserve those identities.

---

# 17. Recommended implementation roadmap

I would organize this into focused delivery phases, with independent review and compatibility decisions.

## Phase 1: Remove everyday friction

**Highest immediate return.**

- [ ] Prevent generators from silently overwriting application-owned files.
- [ ] Make preview behavior consistent.
- [ ] Validate generator inputs before writes.
- [ ] Improve generator success output.
- [ ] Add explicit public and protected controller generation.
- [ ] Improve Wire error explanations.
- [ ] Correct stale documentation imports.
- [ ] Align documentation with generated route composition.
- [ ] Complete HTTP testing method coverage.
- [ ] Improve missing command diagnostics.
- [ ] Address root help discovery reliability.

**Success criterion:** A developer can make a mistake during development, understand it, and recover without searching through framework internals.

## Phase 2: Make testing exceptional

**Highest strategic return.**

- [ ] Preserve application test harness availability as components are enabled.
- [ ] Support isolated component providers.
- [ ] Establish a consistent HTTP testing vocabulary.
- [ ] Support test identities.
- [ ] Provide application-level resource fakes.
- [ ] Add useful HTTP and validation assertions.
- [ ] Demonstrate parallel-safe application tests.
- [ ] Generate meaningful starter tests.

**Success criterion:** A developer can test a realistic authenticated application workflow without starting infrastructure or manually constructing its entire dependency graph.

## Phase 3: Make business application development effortless

- [ ] Integrate Auth and Authz.
- [ ] Establish authenticated principal propagation.
- [ ] Add policy scaffolding.
- [ ] Add service scaffolding.
- [ ] Establish request and validation conventions.
- [ ] Standardize frontend field-error handling.
- [ ] Document complete business workflows.

**Success criterion:** A developer can implement a protected, validated, authorized, tested endpoint using a small amount of ordinary Go.

## Phase 4: Make the application explain itself

- [ ] Resource inventory.
- [ ] Configuration provenance.
- [ ] Expanded About reporting.
- [ ] Component-aware diagnostics.
- [ ] Dependency inspection.
- [ ] Improved Lighthouse navigation and failure context.
- [ ] Shared machine-readable diagnostics.

**Success criterion:** A developer can determine what their application is doing and why without reading generated implementation details.

## Phase 5: Long-term confidence

- [ ] Unified upgrade planning.
- [ ] Reliable file ownership classification.
- [ ] Structural migrations.
- [ ] Executable documentation verification.
- [ ] Developer workflow performance budgets.
- [ ] Framework-owned artifact cleanup.

**Success criterion:** An application created today remains straightforward to maintain several framework releases from now.

---

# 18. My recommendation

If I were deciding where we spend our next concentrated engineering effort, I would choose these five initiatives.

| Initiative | Why |
|---|---|
| **Safe generators** | Developers must trust commands that modify their application. |
| **Application testing** | The largest missing piece of the batteries-included experience. |
| **Error diagnostics** | Improves almost every existing feature without requiring application rewrites. |
| **Auth and Authz integration** | Completes a foundational business application workflow. |
| **Resource discovery** | Makes the growing ecosystem understandable without memorizing configuration conventions. |

The developer experience I would ultimately optimize for is this:

```bash
forj new
forj make:controller invoices --protected
forj make:service invoices
forj make:request invoices:create
forj make:policy invoices
forj dev
```

Then ordinary application code:

```go
func (c *Controller) Store(r web.Context) error {
    input, err := web.BindValid(r, CreateInvoiceInput)
    if err != nil {
        return err
    }

    invoice, err := c.service.Create(r.Context(), input)
    if err != nil {
        return err
    }

    return r.JSON(http.StatusCreated, invoice)
}
```

And an equally straightforward test:

```go
func TestCreateInvoice(t *testing.T) {
    app := apptest.New(t)

    app.ActingAs(accountant).
        PostJSON("/api/v1/invoices", invoice).
        RequireCreated()
}
```

Everything underneath remains explicit, typed, extensible, and inspectable.

**I think GoForj is at the point where removing friction from existing capabilities will create more value than adding another dozen libraries.** The ecosystem is already substantial. Making the everyday experience coherent across its boundaries is the next major opportunity.

The experiments used disposable Projects. The recommendations below are proposed release criteria.

---

# 19. Release readiness by category

**I'd hold 1.0 until a preview, a repeated generator and a component change can all be trusted with an existing Project.** The most consequential failures happened after a successful first run. In one case, tests stayed green after an owner edit vanished. In another, a passing consumer test could no longer resolve its own App package.

## How to read the grades

Each ✓ earns one point and each ✗ earns zero. Read each cell as a criterion. The score is ten times the fraction passed, rounded to one decimal where needed. The CLI keeps its original 24 checks in [section 11A](#11a-cli-ergonomics). Queue has 20 checks across the library and generated App. The other areas each have ten. The different sample sizes reflect the workflows exercised. There is no overall percentage. A single incident can affect several categories.

These are judgments about developer workflows at the recorded revisions. They mix direct experiments, existing executable tests and source inspection. Each section explains the evidence used. An untested backend earns neither a pass nor a failure. A missing convenience can lose a point without blocking release. A destructive write can block release even when nine other checks pass.

My proposed target for 1.0 is at least 9/10 in each area, with no open P0 or P1 findings. Sections 2 through 18 retain the original design proposals. Use the release decisions below for current priorities.

Effort covers the first useful fix. S means a focused change with a regression test, M spans a workflow or multiple packages, and L crosses ownership or compatibility boundaries.

## Release decisions

| ID | Priority | Effort | Finding and owner | Condition for closing |
|---|---|---|---|---|
| G1 | P0 | M | Event generation overwrote an edited file. The maker owns collision detection. | Repeating the command preserves the edited file byte for byte and explains the conflict. |
| G2 | P0 | S | Event generation wrote a file when given `--dry-run`. The maker owns flag validation. | Preview or rejection leaves the tree unchanged, including directories and wiring. |
| T1 | P0 | L | Adding Cache silently removed an imported App test helper. The renderer owns the transition and its plan. | The same consumer passes after the change, or a preflight refusal leaves the old Project intact and describes the conflict. |
| H1 | P1 | M | A new controller's access differs from the protected starter example. | The maker states the access level, supports an explicit choice and verifies it with guest and signed-in requests. |
| A1 | P1 | L | Ledger lacks an example of passing the authenticated user to a service that checks a policy. | One generated example enforces the same owner rule through HTTP and a direct service call. |
| V1 | P1 | M | Field errors differ across the Web example and generated Auth. | A documented form can target both contracts and handle malformed, oversized and invalid input without guessing. |
| C1 | P1 | M | Root help can build an App or omit a runnable command. | First help performs zero builds. New registrations are visible and incomplete discovery is labeled. |
| C2 | P1 | S | Unattended setup and command errors can lose the next step. | The closed-terminal, typo and disabled-component cases identify the actual recovery path. |
| D1 | P1 | M | A missing provider leaves developers to identify the owner file. | Build output names the missing type and gives an appropriate App-specific place to investigate. |
| Q1 | P1 | S | A named queue can leave generated accessors and env contracts out of date without guidance. | The maker updates them or gives a verified command that repairs both. |
| B1 | P1 | M | The sampled public guides teach older imports. | Representative examples compile and perform their documented action with the selected modules. |
| R1 | P2 | M | Operator inventory omits resources needed for day-to-day debugging. | A developer can identify configured queues and Cache without probing providers or leaking values. |
| O1 | P2 | M | Terminal behavior and diagnostic detail vary across commands. | Narrow help, redirected output, route export, source provenance and job summaries have explicit tests. |
| L1 | P2 | S | A SQLite administration example requires CGO. | The example runs in the pure Go setup or explicitly documents and isolates the dependency. |
| F1 | P3 | M | Shell completion and additional makers would improve discovery. | Validate demand and keep completion read-only before adding more commands. |

P0 means I would block release. P1 means I would fix it before 1.0. P2 is useful polish. P3 is a future refinement. Close each incident once, then rerun every affected category. For example, T1 affects application testing and upgrades. Broadening the test helper to every component can continue after the destructive transition is fixed.

## Test setup and limits

I built the CLI from `02277d3e5df4` on macOS with CGO disabled and Go workspace resolution off. I created two Projects in a temporary directory. For a repeat run, start in an empty directory under `/tmp` with the same CLI and Wire available.

```sh
forj new --no-interaction --name Mini --path "$PWD/mini" \
  --module example.com/mini --components cli,web_api,database_sqlite --atlas skip
forj new --no-interaction --name Ledger --path "$PWD/ledger" \
  --module example.com/ledger \
  --components cli,auth,web_api,cache,database_sqlite,events,scheduler,storage,jobs,metrics \
  --atlas skip
```

Both creations succeeded. The plain `go test -count=1 ./...` suite passed in each Project. Ledger also built and passed after generating the job, event and controller. The CLI follow-up in section 11A used a smaller Ledger with a second App. The two fixtures have different component sets. The timings there belong to that earlier run.

Ledger selected `goforj.dev v0.47.1`, Web v0.12.0, Env v3.0.0, Queue v0.7.0 and its Redis driver v0.6.0. This is what the local development CLI generated. An installed release can select different versions. Several sibling directories were on unrelated branches, including Env v2 and an older Queue module path. I excluded those branch results from the grades. For standalone Authz I used tag `v0.2.0`. The docs import check used the local `origin/main` snapshot at `1da23c9`.

| Evidence | What I verified | Limit |
|---|---|---|
| Generated Projects | Fresh tests, tagged Auth tests, HTTP responses, generators, failed wiring, render transition and local job delivery | No browser starter or deployment exercise |
| Framework | Targeted tests in `internal/forj`, `internal/build`, `makecmd`, `internal/generate` and Atlas workflows | No claim of a full framework CI run |
| Selected packages | Direct package tests in Ledger for Web, its Echo adapter, `webtest`, Env, Cache, Storage and Mail | Package results don't cover every optional driver |
| Separate releases | Queue root and nested modules, Authz core, adapters and examples | External services and tagged broker suites remain unverified |
| Documentation | Import inventory, selected generated instructions and Atlas section references | No full site crawl or execution of all guides |

For each regrade, record the revision, generated module versions, operating system, component set and exact failure before editing. Rerun the failing case and a neighboring successful case. Preserve the old score in the change history and state which checks moved. A change in the criteria deserves a new baseline.

## Getting started rubric

**8/10** across 10 checks.

| First criterion | Second criterion | Points |
|---|---|---:|
| ✓ Discover required fields in `new --schema` | ✓ Read component prerequisites before creating files | 2 |
| ✓ Create Mini without a terminal | ✓ Build Ledger without a frontend toolchain | 2 |
| ✓ Find a dev command in the completion message | ✓ Find the test command in the generated README | 2 |
| ✓ Run Mini's health test without Docker | ✓ Start Ledger and reach the health route | 2 |
| ✗ Get an unattended example when no TTY exists | ✗ Get a suggested correction for `weeb_api` | 0 |

The schema says Auth requires Mail, Web API and Cache. I omitted Mail from the explicit selection. Ledger included the Mail package and built successfully. A developer can get through creation and their first test without learning the dependency graph. The rough edge comes before creation if a CI job invokes the wizard. Section 11A records the terminal error.

### Regression check

When no terminal is available, print a minimal unattended invocation and the schema command. Suggest `web_api` for the unambiguous typo. Run both negative cases with closed stdin and no controlling terminal. Confirm no Project is created, then paste the suggested invocation in a fresh directory and run its tests.

## Code generation rubric

**6/10** across 10 checks.

| First criterion | Second criterion | Points |
|---|---|---:|
| ✓ Create a controller in its own package | ✓ Add its constructor to Wire | 2 |
| ✓ Mount the new route | ✓ Compile after generating a controller, job and event together | 2 |
| ✓ Create a namespaced event file | ✓ Register the generated job in the App | 2 |
| ✗ Preserve an edited event on repeat | ✗ Report the collision before replacing it | 0 |
| ✗ Leave the tree unchanged on event preview | ✗ Reject unsupported preview combinations | 0 |

I ran `forj make:event billing:paid`, appended `// retain custom edit` to `internal/billing/paid_event.go`, then ran the command again. It exited 0, printed `✔ generated event internal/billing/paid_event.go` and removed the marker. The subsequent build and tests passed. A green build cannot detect this loss. Section 11A independently reproduces an unexpected write on preview.

### Regression check

Refuse to replace owner edits by default. Check all destination paths and wiring before the first write. In a temporary Project, hash the entire tree before a second invocation, a preview and a deliberately failed registration. Compare bytes, permissions and directory entries afterward. Exercise create and remove separately. Start with [the maker package](../../makecmd) and check every shared writer before closing this finding.

## HTTP development rubric

**8/10** across 10 checks.

| First criterion | Second criterion | Points |
|---|---|---:|
| ✓ Serve a generated health route | ✓ Return 404 for an unknown route | 2 |
| ✓ Mount an injected controller | ✓ Expose the generated endpoint under the API prefix | 2 |
| ✓ List handler names | ✓ Show which route has authentication middleware | 2 |
| ✓ Test a handler without a listening socket | ✓ Check an OpenAPI response with Web's test client | 2 |
| ✗ Identify access level in controller creation output | ✗ Export the route list as JSON | 0 |

I started Ledger with `bin/app http:serve` on loopback after generating `invoices`. Without cookies or an authorization header, `GET /-/health` returned 200, `GET /api/v1/hello` returned 401, `GET /api/v1/invoices` returned 200 and `GET /api/v1/missing` returned 404. The route table correctly showed `auth.RequireAuth` only on Hello of the two business routes. I had to look there to learn what the maker had exposed.

### Regression check

Include the method, final path and access level in the maker result. Preserve existing defaults. Exercise the route through the real router with and without credentials, then compare the observed access with the route table. Add structured export as a separate polish task. Keep handler tests in `web/webtest` and HTTP graph tests in the generated App.

## Request validation rubric

**8/10** across 10 checks.

| First criterion | Second criterion | Points |
|---|---|---:|
| ✓ Bind valid input to a typed value | ✓ Exclude the untrusted ID in Web's create example | 2 |
| ✓ Return 400 for malformed JSON | ✓ Return 413 for the body limit | 2 |
| ✓ Return 422 with a field code for a blank title | ✓ Propagate an operational decoder error | 2 |
| ✓ Reject malformed registration input | ✓ Normalize registration text before use | 2 |
| ✗ Use the same field error structure in generated registration | ✗ Distinguish missing registration fields from malformed JSON by status | 0 |

I ran `TestBindValid` and `TestBindValidPropagatesErrors` in Web v0.12.0. The example returned `{"error":"validation_failed","fields":{"title":"not_blank"}}` for a blank title. Ledger's `internal/auth/controller.go` uses `r.Bind`, trims text and returns 400 with a combined message for absent required fields. A frontend needs two ways to place errors beside inputs.

### Regression check

Specify how new endpoints map malformed input, size limits and field failures. Use one form fixture to check all three plus success. Check exact status and JSON keys. Preserve existing Auth responses for existing clients and publish a migration before changing them. A request generator can wait until this convention works by hand.

## Application testing rubric

**6/10** across 10 checks.

| First criterion | Second criterion | Points |
|---|---|---:|
| ✓ Generate a runnable health test in Mini | ✓ Assemble the HTTP graph in process | 2 |
| ✓ Use isolated SQLite files | ✓ Apply App migrations in setup | 2 |
| ✓ Register cleanup with the test | ✓ Allow a separate package to import the helper | 2 |
| ✗ Keep that import usable after enabling Cache | ✗ Generate an equivalent helper in Ledger | 0 |
| ✗ Warn about the removal in the render plan | ✗ Leave the original test runnable after failed rendering | 0 |

I copied Mini's health test into `internal/consumer/health_test.go`. It imported `example.com/mini/internal/testing/app` and passed in 0.49 seconds. I added only Cache to the component list. The new plan omitted both generated helper files. Rendering removed them, then `go mod tidy` failed resolving the local import. The consumer still existed. A follow-up `go test -mod=mod ./internal/consumer` failed on that import too. This is a real transition failure, even though freshly generated Mini and Ledger both passed their own suites.

### Regression check

First, block the destructive transition before any write if a consumer would break. Then extend [test App composition](../../internal/forj/project_renderer_testkit.go) incrementally. Replay Mini → Cache → Auth → Jobs with the same owner test. For each supported step, run the test twice in parallel with independent state. For an unsupported step, preserve the working Project and explain the limitation before rendering.

## Authentication rubric

**9/10** across 10 checks.

| First criterion | Second criterion | Points |
|---|---|---:|
| ✓ Accept username and email login | ✓ Reject inactive users | 2 |
| ✓ Reject authentication without a JWT secret | ✓ Rate limit repeated failed attempts | 2 |
| ✓ Exercise login, current user and logout | ✓ Revoke all sessions | 2 |
| ✓ Reject expired reset tokens | ✓ Invalidate cached sessions on revocation | 2 |
| ✓ Enforce authentication on the starter route | ✗ Explain why the next generated controller is public | 1 |

All 71 top-level tests in Ledger's `go test -tags integration -count=1 ./internal/auth` passed, including session ownership, reset and verification flows. The plain suite skips these tagged cases. The route experiment above verifies the HTTP boundary separately. The public 200 came from a new example controller with no sensitive content. It does not demonstrate a bypass of the starter's protected route.

### Regression check

Keep the integration suite in the release checklist. In an Auth-enabled App, show the chosen mount when creating a controller and offer an explicit protected destination. Test guest, valid session and revoked session on both route groups. Confirm the same request fails after revocation without restarting the App.

## Authorization integration rubric

**4/10** across 10 checks.

| First criterion | Second criterion | Points |
|---|---|---:|
| ✓ Define typed rules | ✓ Replace role definitions | 2 |
| ✓ Map unauthenticated requests to 401 | ✓ Map a denied decision to 403 | 2 |
| ✗ Offer a first-party Authz selection in the creation schema | ✗ Expose the generated user's principal to an ordinary service by default | 0 |
| ✗ Include a working owner policy example in Ledger | ✗ Demonstrate that policy through the generated HTTP router | 0 |
| ✗ Run the same policy through a generated service test | ✗ Run the tagged release's SQLite administration examples with CGO disabled | 0 |

Authz v0.2.0 tests exercise roles, resources, cancellation and HTTP enforcement. Its middleware tests also check an unexpected error maps to 500. Ledger sets the current user through `r.Set` in `internal/auth/service.go`. There is no generated Authz dependency or invoice policy. A service receiving only `context.Context` still needs an application bridge. The four passes belong to the standalone foundation. The score measures the path into an App. An optional documented example would be preferable to installing Authz in every Project.

### Regression check

Provide a small optional bridge and one owner policy. Call the same service directly and through HTTP as a guest, another user and the owner. Check 401, 403 and success, plus cancellation and a real policy error. Track the SQLite example separately. The administration tests in `examples/integrations` failed because `go-sqlite3` requires CGO. Use a pure Go fixture or clearly isolate that example. The core and middleware suites passed with CGO disabled.

## Configuration rubric

**8/10** across 10 checks.

| First criterion | Second criterion | Points |
|---|---|---:|
| ✓ Generate example and testing env files | ✓ Accept fresh contracts with `env:check` | 2 |
| ✓ Detect drift after adding a queue | ✓ Name the stale files | 2 |
| ✓ Suggest a repair command | ✓ Pass after running the repair | 2 |
| ✓ Support typed fallback on bad input | ✓ Expose strict failure for an invalid integer | 2 |
| ✗ Show the winning source for a key in root help's env commands | ✗ Tell the user to refresh contracts in `make:queue` output | 0 |

Ledger started with current contracts. Immediately after `forj make:queue receipts --workers 2`, `forj env:check` reported `environment contract is stale: .env.example, .env.testing; run forj generate`. I ran that command and the check passed. The maker reported the two updated keys but left discovery of the next step to the developer. Env v3.0.0 separately passed its fallback, strict getter and failed reload tests.

### Regression check

Have the maker give the same repair instruction as the checker whenever it leaves derived files stale. Test fresh creation, a named override and a second generation with no changes. For provenance, set distinct sentinel values in each layer and assert the reported source wins without exposing sensitive values in text or JSON.

## Resource management rubric

**8/10** across 10 checks.

| First criterion | Second criterion | Points |
|---|---|---:|
| ✓ Identify the default database | ✓ Distinguish both storage disks | 2 |
| ✓ Report the configured drivers | ✓ Describe config keys without their values | 2 |
| ✓ Generate a named queue accessor | ✓ Distinguish logical and backend queue names | 2 |
| ✓ Compile several queue drivers | ✓ Expose separate readiness checks for named queues | 2 |
| ✗ Find Cache in the same inventory | ✗ Find the named queues in that inventory | 0 |

The generated `resources:describe --json` listed `db.default`, `storage.default` and `storage.public`. It still reported only those three after I added queues. Cache and queues were in the generated code. The [operator command](../../templates/internal/cmd/resources_cmd.go.tmpl) intentionally has a narrower purpose. Sections 7 and 11A describe the difference.

### Regression check

Keep the operator contract compatible. Let the human inventory explain logical name, backend name, driver, App and whether health was checked. Compare this output against the generated accessors in Ledger with and without a second App. Listing must work with the network unavailable. Run connectivity checks only on explicit request.

## Dependency injection rubric

**8/10** across 10 checks.

| First criterion | Second criterion | Points |
|---|---|---:|
| ✓ Separate owner services from generated wiring | ✓ Identify the owner file in its header | 2 |
| ✓ Register a generated controller provider | ✓ Inject it into the route graph | 2 |
| ✓ Register a job provider | ✓ Make handler registration part of App construction | 2 |
| ✓ Fail on a missing provider | ✓ Show the dependent controller and source location | 2 |
| ✗ Name the owner service set as a possible repair | ✗ Give a focused repair and verification example | 0 |

In a Ledger copy, I added a required `*InvoiceStore` parameter to `invoices.NewController` without registering a provider. `forj build` failed with `no provider found for *example.com/ledger/internal/invoices.InvoiceStore`. The dependency chain led through `appHttpControllerSet` and `httpServerSet`. The first file I would investigate for an App-owned service is `app/wire/inject_services_app.go`. The diagnostic never named it.

### Regression check

Keep the original chain and add a short explanation when the right App is known. Point to `appSet` as a candidate, since a missing constructor and a missing registration need different fixes. Test one missing provider, two competing providers and a provider with the wrong return type. Add the correct constructor, rebuild and request the endpoint. Repeat in a named App to catch incorrect file suggestions.

## Error messages rubric

**7/10** across 10 checks.

| First criterion | Second criterion | Points |
|---|---|---:|
| ✓ Send invalid command diagnostics to stderr | ✓ Return a failing exit status | 2 |
| ✓ Suggest the closest controller command | ✓ Keep the selected App in missing-argument examples | 2 |
| ✓ Identify stale environment files | ✓ Suggest a command that actually repairs them | 2 |
| ✓ Preserve the missing type in a Wire failure | ✗ Translate it into an App-specific next step | 1 |
| ✗ Suggest `build` inside Ledger for `buid` | ✗ Distinguish disabled Events from an unknown command | 0 |

Three errors illustrate the range. The stale env message gave a repair that worked on the first try. The missing provider message gave evidence but required knowledge of App wiring. A valid `make:event` on an App without Events received the same diagnosis as an unknown command. The framework's `TestDiagnoseWireMissingProvider` passed. The output of the normal build still lacked that guidance.

### Regression check

Collect one failing invocation per class and capture both streams, exit status, working directory and selected App. Assert the first useful line and execute the suggested repair in a copy. Preserve the original diagnostic for debugging. If the cause is uncertain, offer an inspection command. Keep this logic in the CLI and build packages so the launcher doesn't need the full Atlas runtime.

## Local development rubric

**8/10** across 10 checks.

| First criterion | Second criterion | Points |
|---|---|---:|
| ✓ Coalesce changes during a busy build | ✓ Preserve build phase order under contention | 2 |
| ✓ Stop after a failed preparation step | ✓ Recover after host build failure | 2 |
| ✓ Cancel work during shutdown | ✓ Avoid leaking workers on repeated shutdown | 2 |
| ✓ Restart a crashed runtime after a good build | ✓ Keep build failures attributable to the correct App | 2 |
| ✗ Avoid building an unbuilt App on first help | ✗ Answer warm controller help within 100 ms | 0 |

The [watcher tests](../../internal/forj/dev_watcher_runner_test.go) cover overlapping builds, host failures, cancellation and shutdown. I reran the busy-build case independently. These checks establish behavior of the controller under test. They don't measure save-to-ready latency on a real laptop. The two measured misses are the help paths in section 11A. Both matter in an active edit session because inspecting a command can itself invoke build work.

### Regression check

Separate inspection from builds. Keep the watcher tests and add a process-level run that saves ten different responses while a build is in progress. Introduce a syntax error, repair it and confirm the last response wins. Check child processes after shutdown and count retained binaries. Record first start, warm edit and recovery distributions with and without a frontend. Set timing thresholds only after collecting comparable runs.

## Observability rubric

**8/10** across 10 checks.

| First criterion | Second criterion | Points |
|---|---|---:|
| ✓ Preserve a transported trace across async work | ✓ Keep receiver cancellation independent | 2 |
| ✓ Mark job panics as errors | ✓ Mark failed dispatch as a producer error | 2 |
| ✓ Bound stored records | ✓ Exercise sensitive header filtering | 2 |
| ✓ Show the job name and queue on a success log | ✓ Include trace and span IDs on that log | 2 |
| ✗ Name the exact SQL dialect through `Queue.Driver()` | ✗ Explain how many of the ten demo jobs completed in a final summary | 0 |

Ledger's generated tests exercise `TestAsyncTraceContinuity`, `TestMessageContextPropagationRetainsIdentityAndReceiverLifetime`, job panic and dispatch failure handling, bounded storage and sensitive headers. During `queue:hello-test` I counted ten greetings. The sampled success logs included attempt, duration, queue, job, span and trace. The demo has no final count. The SQLite runtime reported `database` through the driver API. A person inspecting that value alone can't distinguish SQLite from another SQL driver.

### Regression check

Use the App's known driver configuration when presenting a resource. Keep the library's driver classification stable. For the demo, distinguish submitted, completed and failed work and avoid claiming remote completion on enqueue. Replay one failed request and a retried job in Lighthouse, then verify the correct App, source, attempt and trace. I did not grade the live browser UI in this run.

## Documentation rubric

**8/10** across 10 checks.

| First criterion | Second criterion | Points |
|---|---|---:|
| ✓ Find a test command in the generated README | ✓ Reach the in-process test section from it | 2 |
| ✓ Follow the named queue creation command | ✓ Find the logical and physical name distinction | 2 |
| ✓ Locate the job generated by the Jobs guide | ✓ Find its documented registration file | 2 |
| ✓ Pass the Atlas checkout reference test | ✓ Find driver-specific guarantees in Queue's release docs | 2 |
| ✗ Use Ledger's Web import path in the cookies example | ✗ Use the selected Web adapter path in the HTTP test guide | 0 |

At docs `origin/main` revision `1da23c9` I counted 15 quoted GitHub imports for Web, Notification and Storage across eight guides. The cookies example imports `github.com/goforj/web`. Ledger imports `goforj.dev/web`. The HTTP testing guide also references the old adapter path. The framework's `TestWorkflowDocsAgainstCheckout` passed. That test verifies the referenced documentation sections. It doesn't compile those snippets. An import mismatch alone doesn't prove all 15 examples fail independently.

### Regression check

Start with the eight guides in section 13. Compile each example inside a matching generated Project and run the documented assertion. Fail the check on an unintended second copy of a Go module. Test an intentionally wrong import to prove the check detects it. Keep link checks separate and fix generated material at its source.

## Framework upgrades rubric

**8/10** across 10 checks.

| First criterion | Second criterion | Points |
|---|---|---:|
| ✓ Emit a versioned plan | ✓ Expose target revision and dirty state | 2 |
| ✓ Classify private files separately | ✓ Identify seed files to preserve | 2 |
| ✓ Identify files needing semantic review | ✓ Distinguish derived output | 2 |
| ✓ Report unknown baseline provenance explicitly | ✓ Respect renderer cancellation in tests | 2 |
| ✗ List both test helper removals on the Cache transition | ✗ Keep the previous working state when that render fails | 0 |

The initial Mini plan used protocol 3 and listed 150 paths, including `internal/testing/app/app_generated.go` and `health_generated_test.go`. After adding Cache the plan contained neither path. A reader can't infer the impending deletion from either file's action. The render then failed after the files disappeared. The target was a dirty local build with unknown baseline provenance. This reproduces a component transition under that condition. It does not prove a specific tagged upgrade pair fails.

### Regression check

Treat an unexplained removal as a conflict until the renderer can show it safely. Compare a plan against the actual tree delta on a disposable copy. Check additions, modifications and deletions. A failed apply must leave the prior test runnable. Cover a known tagged baseline, unknown baseline, owner edits and concurrent writes. Share this release blocker with application testing so the same incident is only tracked once.

## Standalone library ergonomics rubric

**9/10** across 10 checks.

| First criterion | Second criterion | Points |
|---|---|---:|
| ✓ Create an in-memory Cache in library tests | ✓ Exercise typed cache fallback behavior | 2 |
| ✓ Check Mail validation across drivers | ✓ Check cancellation across local Mail drivers | 2 |
| ✓ Check Storage manager configuration | ✓ Reject duplicate driver registration | 2 |
| ✓ Exercise Web request helpers independently | ✓ Use the Queue fake without an external broker | 2 |
| ✓ Use a single job definition style across the starter and maker | ✗ Run all sampled Authz administration examples without CGO | 1 |

The selected package suites passed for Cache v0.8.0, Mail v0.4.0 and Storage v0.20.0. Web's test client and Queue's fake also have direct tests. The current starter and framework v0.48.1 job generator both use typed definitions. The separate Authz administration example has an additional SQLite build requirement.

### Regression check

For each sampled library, compile a minimal example in an ordinary Go module and repeat the same operation through Ledger. Capture one failure in each. Keep distinct APIs where the underlying operations differ. Track a portable test setup and a clear example of cancellation for each library. This sample doesn't cover every library in section 15.

## Queue integration rubric

**8.5/10** across 20 checks. This grades the experience of using Queue through GoForj. All three missed checks concern framework commands. Two describe the same stale configuration workflow. The third concerns the scope of an operator inventory. None identifies a defect in the standalone Queue library.

| First criterion | Second criterion | Points |
|---|---|---:|
| ✓ Deliver ten local greetings without a broker | ✓ Bind the example sender to the App's manager | 2 |
| ✓ Create a namespaced job | ✓ Register its handler in the App | 2 |
| ✓ Teach the same typed definition in `make:job` | ✓ Keep manual JSON encoding out of the generated job | 2 |
| ✓ Compile a mixed worker pool and SQLite Project | ✓ Route a logical name to a different physical name | 2 |
| ✓ Consume a payload on the named SQLite worker | ✓ Preserve its ID through serialization | 2 |
| ✓ Wait for running jobs on worker shutdown | ✓ Recover a worker after a panic | 2 |
| ✓ Exercise backoff on a retry | ✓ Test a fake dispatch without a broker | 2 |
| ✓ Reject driver-specific keys on the wrong driver in generation tests | ✓ Document how to drain a backend before switching | 2 |
| ✗ Report the accessor generation step in `make:queue` | ✗ Leave env contracts current after that command | 0 |
| ✓ Expose one readiness probe per configured queue | ✗ Include named queues in `resources:describe` | 1 |

The starter printed all ten greetings and the mixed-driver experiment delivered invoice ID 42. The remaining work belongs to the framework. After creating a named queue, explain how to refresh the derived files. Treat broader discovery as optional polish because the operator inventory currently targets databases and storage. See the [Queue field notes](#queue-field-notes) for the exact commands, the driver evidence and what remains unverified.

### Regression check

Keep a typed job and a legacy job in the same App. Exercise both through the fake, the in-process worker and a named SQLite worker with a different physical name. Check retry and cancellation separately. Require a real broker test before promising cross-process behavior.

## Queue field notes

### The first job works without a broker

I ran `forj queue:hello-test` in Ledger with the default `workerpool` driver. It printed ten greetings and exited successfully. `internal/jobs/example_hello_job_cmd.go` starts workers inside the command for in-process drivers and shuts them down when the command returns. That explains why the example works without a second terminal. A remote producer returning successfully only proves submission. Check the receiving worker separately.

The starter defines a typed job in `internal/jobs/example_hello_job.go`.

```go
var HelloJob = queue.Define[Hello]("hello").Timeout(3 * time.Minute)
```

The command obtains `HelloJob.Sender(c.queues)`. The App registers `jobs.HelloJob.Register(queueManager, jobs.HandleHello)`. A developer following that example can concentrate on the payload and handler.

### The App's framework version determines what the maker generates

I originally scored this workflow 7.5/10. My development CLI selected Queue v0.7.0 and [the fallback framework module](../../internal/coredeps/modules.go) v0.47.1. The starter came from current templates, while the App imported its maker from `goforj.dev/makecmd` at the older version. That combination produced a manually encoded invoice job. I incorrectly counted this as two failures of the current generator.

[Queue PR 54](https://github.com/goforj/queue/pull/54) introduced typed definitions and bound senders. [Framework PR 384](https://github.com/goforj/goforj/pull/384) adopted them in the maker. The latter shipped in framework v0.48.0. I reran the maker in a disposable Project with a local replacement pointing at an archive of framework v0.48.1 and Queue v0.7.0.

```text
$ forj make:job billing:invoice
✔ generated job internal/billing/invoice_job.go
✔ Updated app/wire/inject_jobs_app.go for billing.InvoiceJob
```

The maker wrote `var InvoiceJob = queue.Define[Invoice]("billing:invoice")`. Both jobs used one-line registration in `app/wire/inject_jobs_app.go`.

```go
jobs.HelloJob.Register(queueManager, jobs.HandleHello)
billing.InvoiceJob.Register(queueManager, billing.HandleInvoice)
```

The App built. A second build also passed with a legacy Hello registration and the new typed invoice job. The targeted v0.48.1 maker tests passed. This closes the earlier Q2 finding. When testing a development CLI, record the framework module selected in the App alongside the Queue version before grading generated code.

### The named queue needs a clear next step

I chose a logical queue name that differs from the physical backend name.

```text
$ forj make:queue reports --workers 2 --name production-report-jobs
✔ configured queue reports
✔ updated .env: QUEUE_REPORTS_NAME=production-report-jobs
✔ updated .env: QUEUE_REPORTS_WORKERS=2
```

I ran `forj generate --queue` and verified `Reports()` in `internal/resources/queues/accessors_gen.go`. To isolate the maker's behavior, I then created `receipts` and inspected the file immediately. `Receipts()` was absent. I checked the environment contract before invoking another App command.

```text
$ forj env:check
✖ environment contract is stale: .env.example, .env.testing; run forj generate
$ forj generate
$ forj env:check
✔ Environment contracts are current
```

The accessor was present after regeneration. The maker could tell developers to run `forj generate`. If automatic generation is preferable, measure how much it adds when creating several resources. A batch workflow should still be able to generate once.

### One App, two active drivers

In a copy of Ledger I kept `QUEUE_DRIVER=workerpool`, added `sqlite` to `QUEUE_SUPPORTED_DRIVERS` alongside `workerpool,redis` and set `QUEUE_REPORTS_DRIVER=sqlite` with a temporary file DSN. Generation selected SQLite and SQL core v0.6.0. The App built with CGO disabled.

I wrote a temporary test in the generated queue package. It created the manager, registered a probe handler for `billing:invoice`, started only the reports worker and dispatched through the manager to `OnQueue("reports")`. The handler bound the payload and returned ID `42` through a channel before the ten-second deadline. These are the observed manager values.

| Logical name | Backend name | Runtime driver label | Delivery exercised |
|---|---|---|---|
| `default` | `default` | `workerpool` | Ten greetings in the first run |
| `receipts` | `receipts` | `workerpool` | Configuration only |
| `reports` | `production-report-jobs` | `database` | One SQLite invoice in the mixed App |

The probe used a dedicated handler to check transport and name translation. It did not run the empty generated invoice handler or test persistence through a crash. Start with the manager when dispatching logical names. A direct runtime handle is useful for starting a specific worker. The generated queue README explains why passing the logical name again on that handle bypasses translation.

### Coverage by driver

I tested a clean archive of [Queue v0.7.0](https://github.com/goforj/queue/tree/v0.7.0) at `97a5a0e`. Counts below are passing top-level tests with subtests excluded. Each module ran separately with `go test -count=1 ./...` and no integration build tags. Driver code in the archive and the independently versioned modules selected by Ledger are distinct evidence.

| Module or group | Passed | What the result establishes |
|---|---:|---|
| Root module and packages | 258 | Includes definitions, fakes, dispatch, observer behavior, worker retries and shutdown |
| SQL core | 43 | Shared SQL behavior in its package tests |
| SQLite | 5 | Metadata round trips, retries, schema compatibility and concurrent startup |
| Redis | 42 | Adapter tests including shutdown and handler failures |
| NATS | 34 | Package tests only |
| RabbitMQ | 25 | Package tests only |
| SQS | 29 | Package tests only |
| Temporal | 76 | Standalone adapter tests. The generated driver matrix doesn't include Temporal. |
| MySQL and PostgreSQL | No untagged tests | The generated imports compiled. Live delivery remains open. |
| Examples and integration modules | 1 each | Only their untagged checks ran. The docs module contained no testable Go packages. |

The framework's [queue generator tests](../../internal/generate/queues_test.go) initially had four failures. Their [fixture helper](../../internal/generate/test_fixture_helpers_test.go) uses a relative replacement for the neighboring Queue checkout. That directory was on a branch declaring `github.com/goforj/queue`. The generated fixtures import `goforj.dev/queue`. In a temporary copy with the same framework revision and Queue v0.7.0 as its neighbor, all 12 `TestGenerateQueueFiles` cases passed, including the driver matrix. I left the original checkout alone. Report the resolved sibling revision when this job fails so contributors can distinguish checkout drift from a generator regression.

### What I would verify before changing drivers in production

1. Use a separate producer and worker with a real Redis service. Submit a known identifier, stop the producer and observe the receiving handler. Verify cancellation and graceful shutdown separately.
2. Restart a SQL worker with outstanding work. Record which attempt ran, what the backend accepted and whether the business effect was idempotent. Repeat against each SQL server before claiming parity.
3. Force one transient error and one permanent failure. Compare attempt counts, final state and the diagnostic a developer sees in Lighthouse. Only offer retry or cancellation when the backend supports the action.
4. Run two Apps against one backend with the same logical queue name. Confirm each consumes its own physical destination. Check a renamed queue and an older producer during rollout.
5. Exercise a driver switch with outstanding jobs. Stop old producers, drain the old workers and confirm the old backlog is empty before switching. Selecting another driver doesn't move existing messages. Compare delivery and uniqueness guarantees with the [release's backend notes](https://github.com/goforj/queue/blob/v0.7.0/docs/backend-guarantees.md).

These are proposed release checks. I didn't run the remote services, a crash-recovery exercise or a live Lighthouse session. The local results support the worker pool and named SQLite workflows described above.
