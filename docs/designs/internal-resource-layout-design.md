# Internal Resource Package Layout

## Status

- Design status: implemented in [PR #313](https://github.com/goforj/goforj/pull/313) and released in [GoForj v0.45.0](https://github.com/goforj/goforj/releases/tag/v0.45.0)
- Planning date: 2026-11-14
- Target repository: `goforj`
- Decision scope: package layout and responsibility boundaries in generated Projects

The file inventory records the planning revision and the intended destinations. Follow the [tagged upgrade notes](https://github.com/goforj/goforj/blob/v0.45.0/UPGRADING.md#internal-resource-packages) to migrate a Project.

## Decision

Standardize framework resource families under `./internal/resources/<family>` in generated Projects. Keep application domains flat under `internal/`. The configured event bus uses the package name `eventbus`, leaving `events` available for application event types and subscribers.

The governing rule is:

> Resources are configured dependencies whose instances and lifetime the App manages. Application packages implement the behavior that uses them.

This is a long-term architectural decision. Its justification is the distinction between acquiring configured dependencies and implementing application behavior, independently of migration effort or the scope of current enhancement PRs.

`internal` establishes the application's implementation boundary through Go's import rules. `resources` organizes one coherent category within that boundary. There is no Go package at `internal/resources`, common resource interface, or generic service locator. Each family remains an independent package composed through ordinary typed providers.

The root-level `./resources` alternative would expose ordinary importable packages for managers that depend on a particular Project's configuration and composition. Reusable library contracts and drivers continue to live in their standalone GoForj modules.

## Package Layout

```text
internal/
  resources/
    caches/
    database/
    eventbus/
    features/
    mail/
    notifications/
    queues/
    searches/
    storages/
  auth/
  billing/
  catalog/
  checkout/
  events/
  http/
  logger/
  metrics/
  runtime/
app/
  search.go
  wire/
```

The tree illustrates responsibilities, rather than a mandatory component selection. Disabled components emit no corresponding resource package. Feature, Search, and Notification are available resource components on the inventoried main revision.

| Family | Resource responsibility | Application responsibility |
| --- | --- | --- |
| `caches` | Configured stores and reusable cache handles | Keys, invalidation, and application cache policy |
| `database` | Configured connections, pools, and named connection access | Models, repositories, and transaction workflows |
| `eventbus` | Configured buses, transport integration, and subscription mechanisms | Domain event types, subscribers, and reactions |
| `features` | Configured evaluators, source loading, and refresh | Flag definitions, targeting inputs, and rollout decisions |
| `mail` | Configured mailers and transport integration | Templates, recipients, and decisions about sending mail |
| `notifications` | Configured senders and transport lifetime | Audience selection, preferences, escalation, and fallback workflows |
| `queues` | Configured queue backends and dispatch handles | Job payloads, handlers, and processing workflows |
| `searches` | Configured index handles and backend lifetime | Schemas, document mapping, provisioning, and rebuild workflows |
| `storages` | Configured disks and object-store handles | Object naming, access policy, and business retention rules |

A resource name identifies a configured instance, such as the `checkout` evaluator or `catalog` index. It does not create another package directory. Additional Apps use the same family packages and receive their own configured managers through their Wire graphs. Package placement does not change App isolation or root-resource inheritance.

## Exhaustive Current Placement

This inventory is dated 2026-11-26 and covers framework main at `083b2d9dd6000adfe990284d908168b00010f3dd`. All nine families, including Feature, Search, and Notification, are present on that revision. The six families in the earlier baseline account for 25 possible emitted files. The other three families add nine, giving 34 resource files in the current inventory, including READMEs and tests. Enabled components and instrumentation determine the subset emitted for a particular Project.

### Complete Emitted File Tree

These are the complete destination paths for resource-family artifacts emitted at the inventoried main revision. `metrics_logger.go` is conditional on Database and Metrics. The Feature, Notification, and Search subtrees are controlled by their component selection and driver configuration like the other families.

```text
internal/resources/
  caches/
    README.md
    accessors_gen.go
    manager_gen.go
  database/
    connections.go
    connections_gen.go
    connections_test.go
    fingerprinting.go
    fingerprinting_test.go
    gorm_log_writer.go
    metrics_logger.go
  eventbus/
    README.md
    accessors_gen.go
    bus_integration_test.go
    bus_transport.go
    event.go
    manager_gen.go
  features/
    README.md
    accessors_gen.go
    manager_gen.go
  mail/
    README.md
    accessors_gen.go
    manager_gen.go
  notifications/
    README.md
    accessors_gen.go
    manager_gen.go
  queues/
    README.md
    accessors_gen.go
    manager_gen.go
  searches/
    README.md
    accessors_gen.go
    manager_gen.go
  storages/
    README.md
    accessors_gen.go
    manager_gen.go
```

Driver-specific imports and construction branches remain within their family's generated implementation. This inventory creates no additional package per driver, named instance, App, flag, index document, queue job, or notification channel. Standalone library driver modules remain dependencies rather than copied Project source.

### Authoritative Sources and Destination Mapping

At the planning revision, resource files used flat output paths of the form `internal/<family>/<filename>`. The destination preserves each filename. The bus moves from `internal/events` to `internal/resources/eventbus` and declares `package eventbus`. The other resource families keep their existing package names.

| Family | Focused generator source in GoForj | Focused generator output files | Additional active template output files |
| --- | --- | --- | --- |
| `caches` | `internal/generate/caches.go` | `manager_gen.go`, `accessors_gen.go` | `README.md` |
| `database` | `internal/generate/db.go` | `connections_gen.go` | `connections.go`, `connections_test.go`, `fingerprinting.go`, `fingerprinting_test.go`, `gorm_log_writer.go`, conditional `metrics_logger.go` |
| `eventbus` | `internal/generate/events.go` | `manager_gen.go`, `accessors_gen.go` | `event.go`, `bus_transport.go`, `bus_integration_test.go`, `README.md` |
| `features` | `internal/generate/features.go` | `manager_gen.go`, `accessors_gen.go` | `README.md` |
| `mail` | `internal/generate/mail.go` | `manager_gen.go`, `accessors_gen.go` | `README.md` |
| `notifications` | `internal/generate/notifications.go` | `manager_gen.go`, `accessors_gen.go` | `README.md` |
| `queues` | `internal/generate/queues.go` | `manager_gen.go`, `accessors_gen.go` | `README.md` |
| `searches` | `internal/generate/searches.go` | `manager_gen.go`, `accessors_gen.go` | `README.md` |
| `storages` | `internal/generate/storages.go` | `manager_gen.go`, `accessors_gen.go` | `README.md` |

The focused generators account for 17 of the current inventory's files. They emit source directly; moving template directories does not relocate these outputs. The other 17 files come from active renderer mappings, with source under `templates/internal/<family>/`. Their template source moves to `templates/internal/resources/<package>/`, including `templates/internal/resources/eventbus/`. Publishing preserves each template basename and removes the `.tmpl` suffix. Generator implementation and generator tests stay in the GoForj repository's tooling packages.

Database connection fingerprinting, GORM log formatting, and the private query metrics logger stay together in `resources/database`. They adapt the database handle and its SQL operations to shared logging, metrics, and inspect services. Likewise, family observer interfaces, operation-event metadata, and observer chaining move with their generated managers. The namespace admission rule classifies the package's primary responsibility; it does not require extracting every private instrumentation helper from a resource implementation.

### Present Source Files That Are Not Emitted Today

The database source directory contains three additional files without current renderer or generator publication mappings:

| Current repository source | Source destination | Project output status |
| --- | --- | --- |
| `templates/internal/database/README.md` | `templates/internal/resources/database/README.md` | Source documentation, currently read by a documentation contract test and linked from context; not an emitted Project README |
| `templates/internal/database/connections_integration_test.go.tmpl` | `templates/internal/resources/database/connections_integration_test.go.tmpl` | Retained integration-test template; not currently emitted |
| `templates/internal/database/connections_generated_integration_test.go.tmpl` | `templates/internal/resources/database/connections_generated_integration_test.go.tmpl` | Retained generated-connection integration-test template; not currently emitted |

These sources belong to the database family, but they are not extra files in the emitted tree above. Relocation must update their source consumers and imports. Activating or retiring an inactive template is a separate explicit decision, rather than an accidental side effect of changing paths.

### Exact Splits Within Current Resource Directories

Two source files currently stored beside resource implementations belong outside the new namespace:

| Current source and output | Source and output after the split | Responsibility |
| --- | --- | --- |
| `templates/internal/events/topics.go.tmpl` -> `internal/events/topics.go` | `templates/demo/internal/events/topics.go.tmpl` -> `internal/events/topics.go` for the selected demo | Monitoring payloads and topic constants remain application event contracts. They stay in the application event package when the bus moves to `resources/eventbus`. |
| `templates/internal/mail/auth_delivery.go.tmpl` -> `internal/mail/auth_delivery.go` | `templates/internal/auth/mail_delivery.go.tmpl` -> `internal/auth/mail_delivery.go` | The auth-specific implementation of `auth.Delivery` consumes `resources/mail`; generic mail transport no longer imports auth. |

The monitoring payloads are `MonitorPolling`, `MonitorStatusChanged`, `MonitorDown`, and `MonitorRecovered`, with their corresponding topic constants and methods. They remain in the application event fallback so consumers can retain the payload package while changing bus references separately. Demo-owned file reconciliation remains distinct from preserved user-created events in the same directory; moving a template source does not change its overwrite policy by implication. A non-demo Project needs no empty `topics.go` solely to accompany a bus.

Grouped event and subscriber makers keep their chosen domain destinations, such as `internal/billing`. Ungrouped makers retain the application-owned `internal/events` fallback. The preceding table identifies all exceptions within the nine current resource template directories; the three source-only database entries are classified separately above.

### All Other Current Internal Template Packages

Every other top-level package in `templates/internal` remains outside `internal/resources`:

| Packages | Responsibility retained outside resources |
| --- | --- |
| `auth` | Accounts, sessions, OAuth flows, security policy, and auth delivery contracts and adapters |
| `cmd`, `konghelp`, `makecmd` | Commands, presentation, inspection, resource shells, environment editing, and application makers |
| `hello`, `monitoring` | Example and application behavior |
| `http`, `router` | HTTP hosting, ingress, routing, readiness presentation, frontend serving, and API descriptions |
| `jobs`, `schedules` | Worker and scheduler hosts, handlers, execution policy, and runtime diagnostics |
| `maintenance` | Application availability control, including its cache-backed implementation |
| `runtime` | Lifecycle, source context, timeouts, App metadata, discovery, and host coordination |
| `logger`, `metrics`, `inspects`, `observability` | Logging, instrumentation, propagation, capture, aggregation, observer adapters, and export |
| `lighthouse` | Diagnostics, protocol, runtime connections, UI, and assets |

Resource-related names do not change the following specific destinations:

- `internal/observability/cache_observer.go`, `event_observer.go`, `mail_observer.go`, `queue_observer.go`, and `storage_observer.go`, together with the existing cache, event, queue, and storage observer tests, remain shared telemetry adapters.
- `internal/metrics/cache_metrics_gen.go` and `cache_metrics_gen_test.go` remain metric collection code.
- `internal/inspects/propagation_gen.go` and `propagation_test.go` remain shared Queue/Events trace propagation. The focused generator emits the first of these outside the resource families.
- `internal/jobs/worker_logger.go` remains worker runtime support even though its logger is injected into queue construction.
- All files in `internal/cmd`, including cache/database shells, resource description, health, and event-pipeline commands, remain command surfaces. Their resource imports change without moving their files.
- All App assembly, manager-provider sets, resource observer attachment, readiness adaptation, and cleanup wiring remain under `app/wire/` or named-App equivalents. `app/search.go` and `app/<name>/search.go` remain schema definitions.
- `containers/observability/vmagent/metrics-targets.json`, the other non-resource artifact in the combined generation output contract, remains container configuration.
- Environment contracts, `.goforj.yml`, module files, migrations, storage directories, Compose services, and dashboards retain their own locations.

The demo packages `alerts`, `appsettings`, `models`, `monitoring`, and singular `notification` remain application packages. In particular, the entire demo `internal/notification` provider set stays outside the plural `resources/notifications` family: stored channel policy, provider rendering, repositories, and dispatch workflows are domain behavior. Demo migration sources publish beneath Project `migrations/`, not the resource namespace.

All Gopher Eats `internal/eats` code, including event payloads, subscriptions, jobs, and its workflow-specific HTTP client, remains application behavior. All templ/HTMX `internal/starterui` files, generated templ projections, other frontend sources, and assets retain their existing application locations. Maker-generated models, repositories, jobs, schedules, commands, controllers, events, and subscribers remain in their selected application packages.

### Historical Artifacts Are Retirement Inputs

The generator's [legacy artifact lists](../../internal/generate/legacy_artifacts.go) describe old generated files to retire or reconcile. They are not additional resource files to recreate in the target tree:

| Historical package | Listed legacy filenames |
| --- | --- |
| `internal/caches` | `runtime.go`, `manager.go`, `stores_gen.go`, `config_gen.go` |
| `internal/events` | `driver.go`, `driver_gen.go`, `factory.go`, `bus_redis.go`, `bus_inproc.go`, `helpers.go`, `driver_test.go`, `factory_test.go`, `bus_redis_test.go`, `bus_inproc_test.go`, `helpers_test.go` |
| `internal/mail` | `manager.go` |
| `internal/queues` | `runtime.go`, `manager.go`, `queues_gen.go`, `config_gen.go` |
| `internal/storages` | `runtime.go`, `manager.go`, `disks_gen.go`, `config_gen.go` |

Retain controlled old-path reconciliation separately from active namespaced output ownership. Component cleanup inventories also include shells, observers, metrics, and dashboards; membership in one cleanup operation does not move those support files into a resource package.

## Admission Rule

A new resource family must satisfy all four conditions:

1. It binds one or more independently configured logical instances, such as a connection, disk, index, evaluator, sender, or client.
2. Its application-facing result is a reusable, domain-neutral handle for application work. Hosting, coordinating, or instrumenting the App's own execution belongs to runtime and support packages.
3. App composition owns construction, initialization, and release where applicable. Consumers use the resulting handles without constructing a separate backend per operation.
4. Domain entities, business decisions, schemas, and execution orchestration remain outside the resource implementation.

An instance can be in-process, file-backed, or remote. A network connection, external service, or nontrivial close operation is not a prerequisite. A configuration knob, injected constructor, or generated source file is not sufficient by itself.

The [resource catalog](../../project/resource_catalog.go) already distinguishes configured resource families from backing services such as Redis and Postgres. The catalog and the family layout must agree, but catalog membership must follow this admission rule. Adding a catalog entry does not establish an architectural justification on its own.

## Boundaries as the Framework Grows

Placement follows responsibility rather than the name of a technology.

| Capability | Boundary |
| --- | --- |
| Secret stores | Configured secret-provider bindings can form a resource family. Secret values, application configuration, and authorization policy stay outside it. |
| Outbound HTTP | Framework-managed client bindings can qualify. A billing-specific API adapter belongs with billing, and a generic HTTP helper needs no resource wrapper. |
| Model providers | Configured model-provider clients can qualify. Prompts, tools, agents, and business workflows remain application behavior. |
| Metrics and logging | App instrumentation, collection, output policy, and export runtime remain in their support packages. A separately configured client for querying an external metrics service can qualify as a resource. |
| HTTP serving | Servers, routes, controllers, and ingress assembly remain runtime or application behavior. |
| Scheduling | The execution host and scheduled work remain runtime and application behavior. A configured client for an external scheduling service can qualify separately. |
| Auth | Account, session, and security policy remain under auth. Configured identity-provider client bindings can qualify as resources. |

These examples establish a test for future proposals rather than reserving new packages now. They do not require creating a manager for every imported library.

The namespace must not accumulate generic `common`, `services`, `clients`, or `helpers` packages. Private helpers belong to the family that needs them. Cross-cutting runtime support retains its own package. Resource families may use support such as logging and instrumentation, but must not import application domain packages to acquire their dependencies.

The framework also uses resource terminology for discoverable development URLs. The exploratory [Resource Registry Design](resource-registry-design.md) describes App, OpenAPI, Mailpit, and dashboard links. That model is separate from dependency bindings. Its implementation must use a discovery or links namespace rather than taking ownership of `internal/resources`.

## Application and Resource Composition

Services continue to receive typed dependencies. Changing an import from `example.com/shop/internal/caches` to `example.com/shop/internal/resources/caches` does not change the leaf package name `caches` or the consumer's `*caches.Manager` parameter type spelling.

App accessors retain their existing names and signatures apart from the qualified package paths of relocated framework types. Examples include `App.Caches()`, `App.Storage()`, `App.Mail()`, `App.Events()`, and `App.Queues()`. Feature, Search, and Notification accessors follow the same rule.

Wire constructs each App's manager graph and retains its existing cleanup responsibilities. Application providers remain under `app/wire/` or `app/<name>/wire/`. The namespace introduces no global resource registry, universal lookup API, hidden lifecycle, or implicit cross-App sharing.

Search demonstrates the intended direction: App-owned `SearchDefinitions()` supplies domain schemas to the resource manager. The manager does not import the owning App or choose its schema migration policy. Provider code at the composition boundary connects those responsibilities.

## Separate Existing Mixed Responsibilities

Adopting the namespace requires a clean responsibility boundary within the packages themselves.

### Events

The current `internal/events` package contains bus support alongside application event types. Ungrouped `make:event` and `make:subscriber` output also defaults there.

Move framework bus support to `internal/resources/eventbus` with the package name `eventbus`. Keep application event payloads and subscribers under their owning domains. Preserve `internal/events` as an application-owned fallback for ungrouped event and subscriber makers; grouped commands continue to select domain packages such as `internal/billing`.

Generated application code imports the resource bus package where needed. It must not be moved wholesale into the resource namespace merely because its current package also contains bus support.

An ungrouped subscriber's Wire set can import `internal/events` and `internal/resources/eventbus` with ordinary Go imports. It refers to application constructors through `events` and the configured manager through `eventbus.Manager`. Import insertion, constructor references, Wire generation, and removal identify packages by import path.

Existing source can use a single `internal/events` import for both framework bus symbols and application payload symbols. Migration must distinguish those references and split the import where needed. Application files already inside `internal/events` may also reference framework bus types without an import qualifier. Those references need explicit reconciliation when bus support moves. A blanket package-path replacement cannot perform this separation safely.

### Mail and Auth

The current mail package contains `AuthDelivery`, which implements the auth delivery contract and imports auth-owned payloads.

Place that integration at the auth or App composition boundary. The generic `internal/resources/mail` package owns mailer configuration and transport mechanics without importing auth. Message decisions and auth-specific rendering remain outside the resource family.

### File Ownership

The resource directory describes responsibility, not a blanket overwrite policy. Framework-generated files, preserved extension files, and application-owned adapters retain explicit file-level ownership rules. Directory ancestry alone cannot authorize regeneration or deletion.

Application behavior makers must not implicitly select `internal/resources` from a grouped name or output default. Reserve that namespace in the namespaced layout and reject application-behavior maker destinations beneath it with a diagnostic pointing to domain placement. Resource generators and documented resource implementation extension points retain their own ownership contracts.

## One Path Contract Across Framework Surfaces

Rendering, focused generation, maker output, inspection, cleanup, and upgrade snapshots must consume one Project layout decision. No surface may independently infer a destination from the presence of a resource directory.

The implementation must update these surfaces together:

- Generator output paths, module/import publication, and legacy cleanup contracts.
- Resource template mappings, App assembly, Wire providers, observers, runtime discovery, and shell commands.
- Application makers that import resource types, including jobs, repositories, events, and subscribers.
- Starter kits, demos, Gopher Eats, executable scenarios, integration fixtures, and largest supported compositions.
- Component removal, disabled-component residue checks, and framework upgrade artifact ownership.
- Public documentation, generated examples, and Atlas ownership, guidance, and evaluation paths where they reference the layout.

The [generation output contract](../../internal/generate/output_paths.go) is one existing source of authoritative paths. The implementation should extend the existing contracts rather than introduce a second independent path catalog. The [generated-module import scan](../../internal/generate/module_requirements.go) also constructs `internal/<package>/<filename>` paths and includes both resource packages and the retained `inspects` support package. It must use classification-aware path resolution rather than inserting `resources` for every generated file. Template sources and generators remain authoritative; checked-in projections must be regenerated.

CLI implementation packages in the GoForj repository are a different scope. This design does not relocate `goforj/internal/forj/resources`, the Project catalog, or the framework's own tooling packages simply because their names contain resources.

## Compatibility and Rollout

The destination architecture is one consistent nine-family namespace. Compatibility handling must preserve that decision without silently relocating application source during ordinary rendering.

| Concern | Contract |
| --- | --- |
| Source and API | Moving package import paths changes application source, including preserved Wire providers and resource types exposed through App methods. Reconcile these explicitly. |
| Configuration | Resource names, component flags, environment keys, provider selection, and App inheritance retain their meanings. Record layout identity independently of which components happen to be enabled. |
| Persisted data | Database schemas, queue identities, cache keys, object paths, and search index locations retain their meanings. A Go source path move does not justify changing them. |
| Runtime behavior | Preserve construction, lazy initialization where supported, readiness, refresh, shutdown, and cleanup behavior for each family. |
| Operations | Existing Projects need a reviewable source migration and a recoverable failure path. |
| Minimum Go version | This layout change introduces no minimum Go version increase. |

Starting in v0.45.0, new Projects use the namespaced layout. Existing Projects with the flat layout run an explicit migration to reconcile framework output and application-owned imports.

The CLI records the Project-wide layout as `resource_layout: resources-v1` in `.goforj.yml`, including Projects with every resource component disabled. Apps and resource families within one Project share that layout. Use `forj resources:migrate --diff` to preview the migration and `forj resources:migrate --apply` to publish it.

Every mutating surface must apply the same interpretation contract:

- New Project creation records the namespaced identity before publishing its resource output.
- An existing Project with absent identity retains legacy interpretation. Absence is not permission to rewrite source or overwrite conflicting namespaced artifacts.
- A supported explicit identity selects its recorded layout independently of enabled components.
- Malformed, unsupported, or conflicting identities fail before Project filesystem or configuration mutation. If multiple provenance records carry identity, disagreement blocks publication.
- Existing artifacts that contradict the selected identity require explicit reconciliation. Their presence may reveal a conflict, but must not silently select a different layout.

Configuration loading, frozen upgrade inputs, render input digests, and artifact snapshots must preserve and account for layout identity. Keeping an unknown field during one config read is insufficient if a later projection discards it.

Migration must plan framework-owned moves, import rewrites in preserved App/domain source, ownership conflicts, application event retention, and old artifact retirement before publication. It must validate the staged result and advance recorded layout only after success. Existing read-only upgrade inspection is not an automatic import migration engine. Follow the transaction and preservation requirements in [Render Ownership And Upgrade Reconciliation](render-upgrade-reconciliation-design.md).

Compatibility forwarding packages may be used only when they refer to one canonical implementation and preserve type identity. They must not construct parallel managers or duplicate clients, refresh workers, subscriptions, or cleanup ownership. They cannot be assumed to preserve arbitrary same-package application extensions.

## Implementation Acceptance Criteria

Implementation is complete when all of the following hold:

1. Every enabled resource family in a namespaced Project follows the namespace contract. Fresh Projects omit disabled families and the generator emits no umbrella package. Legacy Projects retain their recorded layout until explicit migration.
2. Domain packages remain flat; application events, schemas, job handlers, and auth delivery policy stay outside resource implementations.
3. All path-producing and path-inspecting surfaces agree for the recorded Project layout. Repeated rendering and generation produce no further diff.
4. Default and additional Apps retain independent manager graphs, existing named-resource inheritance, and correct lifecycle behavior.
5. Fresh maximum-component and mixed-App compositions compile, build, and execute relevant resource behavior tests.
6. Application makers create and remove domain code in the intended packages while importing the correct resource types. Ungrouped event and subscriber tests exercise the `events` and `eventbus` packages through creation, Wire generation, compilation, and removal without losing the bus import or confusing constructors.
7. Customized legacy Projects retain working imports until migration. Migration preserves owner files, separates mixed framework/domain references, handles conflicts without partial publication, and is repeatable after success.
8. Disable/re-enable transitions and generated-file retirement preserve application-owned neighbors.
9. Backup, local-provider switching, inspection, and shell commands retain resource identity and storage semantics.
10. Root and relevant nested Go modules are validated, intentional sibling replacements are preserved, and released-module resolution is checked with `GOWORK=off` where applicable.
11. Authoritative templates, generated examples, public documentation, and Atlas path policies agree with the implemented layout.
12. Layout identity tests cover absence, supported identities, malformed values, unsupported values, conflicting provenance, contradictory artifacts, and all-components-disabled Projects. Failure leaves Project state unchanged, and frozen upgrade inputs and snapshots retain the selected identity.
13. Reconcile the exhaustive placement inventory against actual renderer mappings, focused generator output, and retained source-only files. Update the inventory explicitly when a family gains an artifact; inactive templates and historical cleanup entries must not silently become new emitted files.

Tests must exercise actual generated code, retained custom providers, and resource behavior. A search-and-replace assertion over template strings is insufficient evidence for the namespace contract.

## Alternatives Considered

| Alternative | Architectural assessment |
| --- | --- |
| Flat resource families under `internal` | Simple and legitimate, but configured dependency managers compete with application domains for names and become harder to distinguish as the ecosystem grows. |
| Root `resources` | Organizes the category but omits the application implementation boundary supplied by `internal`. |
| `internal/infrastructure` | Broad enough to absorb servers, telemetry, auth, deployment, and application adapters without a precise admission rule. |
| `internal/forj` | Groups by framework provenance rather than responsibility and can become a bucket for unrelated support mechanisms. |
| Namespace only the three new families | Gives equivalent resource families two locations and weakens the convention. |
| A universal resource abstraction | Adds coupling between families with different APIs and lifecycle needs. Directory organization requires no such abstraction. |

The chosen layout gives one recognizable dependency category a stable home while preserving independent packages and prominent application domains.

## Related Sources

- [App Structure](../context/app-structure.md)
- [Runtime Architecture](../context/runtime-architecture.md)
- [Generated App Extension Points](../context/generated-app-extension-points.md)
- [Resource catalog](../../project/resource_catalog.go)
- [Generation output paths](../../internal/generate/output_paths.go)
- [App assembly template](../../templates/wire/app.go.tmpl)
- [Render Ownership And Upgrade Reconciliation](render-upgrade-reconciliation-design.md)
- Framework resource integrations: [Feature #274](https://github.com/goforj/goforj/pull/274), [Notification #273](https://github.com/goforj/goforj/pull/273), and [Search #276](https://github.com/goforj/goforj/pull/276).
