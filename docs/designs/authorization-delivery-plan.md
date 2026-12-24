# Authorization library delivery plan

The December 11 proposal defines the acceptance criteria. The implementation record below tracks verified behavior and remaining work. The historical experiments use the versions identified in each entry.

## Implementation record

The framework selects published `authz v0.3.1`, `rbac/ormrbac v0.1.0` and GoForj ORM v0.7.0. Authz v0.3.1 publishes the reviewed performance changes from `4a0a073`. GoForj v0.59.0 first pinned authz v0.3.0 and the ORM adapter. Auth integration selects an `authapp` pseudo-version. The generated tests resolve `ormauth` through that dependency. See the [library changes](https://github.com/goforj/authz/pull/4), the [framework integration](https://github.com/goforj/goforj/pull/434), and the [upgrade guide](../../UPGRADING.md#update-authorization-to-v031).

| Area | Verified behavior | Status and limits |
| --- | --- | --- |
| Standalone | Authz and its standalone examples passed race tests on Go 1.24.13. A fresh public-proxy consumer passed static grants, scoped edits, revocation, history and cancellation against v0.3.1 with normal checksum verification, the workspace disabled and no replacements. The root module has no dependencies. | The published root artifact is verified. |
| Source and data compatibility | v0.1.0 and v0.2.0 contain the published `authzadmin` package. v0.3.0 removes that package. Existing consumers must change imports when upgrading. SQL and ORM share the seven `authz_` tables, prefix support, and revision history. The administration suite tests old-schema upgrades and cross-adapter reads. | Final package decision recorded at `11b0dd8`: use `rbac` and `rbac/ormrbac`. The restored `authzadmin` package has been removed. Old consumers migrate their imports. The v0.3.1 patch preserves the v0.3.0 public API and persisted formats. |
| ORM and account provisioning | The Go 1.27 adapter uses native ORM records and transactions. The generated [enrollment test](../../internal/forj/testdata/authorization/portal_test.go.txt) checks one outer transaction for the account and its assignment, including rollback and an independent worker read. The [driver test](../../internal/forj/testdata/authorization/provisioning_driver_test.go.txt) also checks the database audit count and a separate process revoking the grant on PostgreSQL and MySQL. | The published v0.3.1 SQLite consumer and generated API/worker provisioning checks passed with ORM v0.7.0. Both largest supported MySQL and PostgreSQL compositions passed their complete generated suites and native provisioning race tests. PostgreSQL excludes the MySQL-only Demo App. |
| Framework | The generated tests execute the default-deny policy with equal, different and empty IDs and a canceled context. They exercise sign-in, route classification, a role editor, conditional edits, commands, schedules, queued revocation, and provider changes made by a separate role-store instance. The [ownership scenario](../../internal/scenarios/specs/article-authorization.yaml) requires no role tables. A second generated app exercises its own session lookup, membership scope, stored notes, and app audit records from real HTTP routes. The App preserved its files across two renders. The [collection tests](../../internal/forj/testdata/authorization/custom_test.go.txt) check filtering before pagination, search, counts, CSV exports, audit visibility, and atomic bulk edits. The largest MySQL and PostgreSQL [render cases](../../internal/rendercheck/matrix.go) include both authorization components and passed the build and test checks. A Project generated with the v0.57.0 CLI kept its public route and user test after rerendering and selecting the published v0.59.0 module. It gained no authorization dependencies or schema. | Published-module API/worker, all loading modes and custom identity checks passed with authz v0.3.1, ORM v0.7.0 and GoForj v0.61.0. Regeneration preserved user files. |
| Distributed scale | The PostgreSQL workload below passed with up to a million stored users. Separate integration tests cover two processes, delayed fills, restart, revocation, and Redis recovery. The default [App provider](../../templates/app/rbac.go.tmpl) resolves memberships per user and checks the primary revision. Full-scope loading and startup loading remain explicit choices. | The published v0.3.1 PostgreSQL/Redis fixture passed queued revocation, denied HTTP writes, conditional-write ordering and outage recovery. The full million-user workload passed on the published modules with ORM v0.7.0, including cache-cardinality, returned-row, query and revocation budgets. |
| Release readiness | The compatibility change and published pins have upgrade notes. The evidence includes local tests, clean consumers, generated fixtures, an Atlas verifier calibration and the workflow documentation check. Atlas guidance covers scoped collections and atomic edits. The existing authentication route verifier passed its calibration. | Authz v0.3.1 is published and its tag CI passed. Three fresh v2 provider pairs passed every behavioral check. See [PR #455](https://github.com/goforj/goforj/pull/455) for the pin update and final CI status. The local evaluation backend provides diagnostics, not isolated workflow conformance. |

The follow-up review reran race tests across the library, ORM adapter and both example modules, plus library vet, generated README checks, all Atlas packages and render-check unit tests. The article verifier calibration accepted the working generated App and an alternate using an ordinary bounds error. It rejected six compiling variants. Those variants remove workspace isolation, ownership or cancellation checks, paginate before filtering, accept an invalid index, or mutate a batch before validating its entire selection. The review found no additional source defects.

### Published consumer check

The final package layout uses `github.com/goforj/authz/rbac` and the separate `github.com/goforj/authz/rbac/ormrbac` module. The user's decision to finalize these packages supersedes the earlier goal requirement to preserve the `authzadmin` source import. The existing schemas, prefixes, revisions and historical data retain their compatibility requirements.

The original v0.1.0 and v0.2.0 management and SaaS examples passed against their respective releases. Selecting v0.3.0 requires migrating `authzadmin` imports and qualifiers to `rbac`. The final candidate follows the same migration. See the [framework upgrade instructions](../../UPGRADING.md#update-authorization-dependencies). The earlier compatibility experiment and its test logs are historical evidence. The candidate removed that package at `11b0dd8`.

The final candidate at `11b0dd8` passed the Go 1.24.13 root race suite with all 1,345 statements covered and the ORM adapter suite with all 139 statements covered. All executable examples passed. README generation ran twice with matching generated-file checks. A clean archive consumer migrated the v0.2.0 management and SaaS examples by replacing only the import path and qualifiers, then passed with `GOWORK=off` and no module replacements. The quick start also ran successfully.

The generated HTTP and Redis worker fixture passed against the final archive with the published GoForj v0.59.0 CLI and no replacements. It denied all queued tickets after revocation, preserved the original report during concurrent HTTP requests and Redis recovery, and rejected the report whose permission was revoked while its audit write waited. The archive was unpublished when this check ran.

### Generated Apps and database drivers

The Desk fixture uses its own session resolver and role scope. Its HTTP tests run with the race detector. The same account ID can appear in two workspaces. It checks the visible count and page after filtering, compares the export with the filtered result, and restricts audit history to visible records. A mixed batch rolls back when the second item belongs to someone else or the audit insert fails. The fixture verifies the stored titles and audit count after each attempt.

For the database checks, create a disposable Project with the full component set, module path `example.com/maximum`, and a single database driver. The demo preset selects MySQL. Use the regular Project for PostgreSQL. Run `forj migrate` twice with the database configured for that Project. The second run should apply zero migrations. Copy [the driver test](../../internal/forj/testdata/authorization/provisioning_driver_test.go.txt) to `internal/testing/app/provisioning_driver_test.go` in the generated Project. Run the test from the Project root with the same database settings. Set `GOFORJ_TEST_AUTHORIZATION_DRIVER` to `mysql` or `postgres` to match the selected driver.

```sh
go test -race -mod=readonly -count=1 -v -run '^TestProvisioningDriver$' ./internal/testing/app
```

The test creates a synthetic account and a unique scope. It forces a rollback and checks the account, grants, and audit rows. A retry commits them. The test then starts a second process using the generated provider. The first process must deny the next lookup after that process revokes membership. The ordinary generated App test kit uses SQLite, so this fixture opens the configured database directly.

The separate multi-App test ran with `-tags="integration multiapp"` and verified the authorization migration owner, two independent SQLite databases and an empty second migration run. The generated API and worker composition passed the framework authorization suite with the race detector.

The driver run selected `goforj.dev v0.58.0`, `authapp v0.0.0-20261222061714-a6ff9ac27482`, `ormauth v0.0.0-20261222061203-76c51b550570`, `authz v0.3.0`, `ormrbac v0.1.0`, and `goforj.dev/orm v0.6.0`. The generated Projects used published modules without replacements. The separate render matrix built against the framework checkout. MySQL applied 28 migrations in the demo. PostgreSQL applied 11 migrations in the regular Project. The MySQL demo logged a missing `app_settings` table on the initial migration. The next invocation completed the monitoring backfill after the table existed. The authorization migration ran once in both Projects.

### Revocation across a generated HTTP server and worker

Run the [distributed fixture](../../internal/forj/testdata/authorization/distributed.py) from the framework checkout on macOS or Linux. Use Python 3, Go 1.27, the CLI built from this checkout, and Docker with the local images `postgres:16-alpine` and `redis:7-alpine`. The runner creates a Project under `/tmp`, starts both services on loopback, and removes the Project and containers on exit.

```sh
python3 internal/forj/testdata/authorization/distributed.py "$(command -v forj)"
```

The fixture adds a [report controller and job](../../internal/forj/testdata/authorization/dispatch.go.txt) through App-owned routes and Wire injectors. It renders twice and checks that the second render leaves every Go source byte-identical. It builds with the race detector and resolves the published modules listed above with `GOWORK=off` and no replacements. Redis handles the queue and the default grants cache. The HTTP process keeps sessions in memory.

The [test](../../internal/forj/testdata/authorization/dispatch_test.go.txt) signs in through the generated login endpoint. The server derives the subject from the session even when the client sends a different subject. A separate store writes role edits to PostgreSQL. The same session receives HTTP 403 after each revocation.

| Worker state when the request was accepted | Revision at execution | Decision | Total reports |
| --- | --- | --- | --- |
| Before startup | 2 | Denied | 0 |
| Running after the grant was restored | 3 | Published | 1 |
| Paused after a successful publish | 4 | Denied | 1 |

The test checks each ticket's subject, decision and revision in PostgreSQL. The worker checks grants at execution and commits the report and its audit row together. The queued revocations commit before the worker checks the grant. The final case blocks the worker's audit insert after it reads revision 9, commits revocation at revision 10 and releases the audit lock. The report insert checks the current role revision in the same SQL statement. A mismatch rolls back the report transaction and its audit row. The worker reloads grants and records a denial at revision 10.

The original worker published a second report at revision 9 after the external revocation committed. The regression test reproduced that result before the change. Framework commit `81683d59` conditions the report insert and reloads grants after a conflict. The regression passed with the published authz v0.3.0 and the local candidate archive. The candidate run also checked that the failed attempt left no revision 9 audit row. The conditional insert uses PostgreSQL READ COMMITTED so it observes edits committed before that statement's snapshot. An edit committed after the snapshot can overlap the transaction. Applications choose their synchronization rules when stricter ordering is required.

### Concurrent traffic and cache recovery

The same fixture pauses a warm worker, accepts 128 distinct report tickets from 32 concurrent clients, commits a revocation and resumes the worker. Another 512 requests receive HTTP 403. The test compares every accepted ticket with the PostgreSQL audit rows at revision 6. It rejects extra audit rows and verifies that the original report is still the only business row, with its original ticket and subject.

The fixture then warms a protected read, pauses the disposable Redis server for 6.5 seconds and revokes the grant through PostgreSQL. The generated server returns a generic HTTP 500 when the cache lookup times out. The same session receives 403 after Redis resumes and 200 after the grant is restored. The test runs the cache check on a read-only route to isolate authorization from queue availability.

The published GoForj v0.59.0 CLI selected authz v0.3.0, ormrbac v0.1.0 and ORM v0.4.1. The same fixture passed with the development CLI at `628c2835` and the local archive of `4ef7777`. Each run used `GOWORK=off` and no module replacements.

The published CLI run measured 461 accepted requests per second with 101.48 ms p99. The denied requests reached 1,438 per second with 45.32 ms p99. These short waves include the race detector, a real session, Redis and PostgreSQL on loopback. They measure the generated HTTP path, including queue submission for accepted requests.

### Unpublished candidate

The generated Project checks used a local replacement for `github.com/goforj/authz` at `4ef7777` with `GOWORK=off`. They retained the published `ormrbac v0.1.0` and the Auth module versions above. Both MySQL and PostgreSQL passed the enrollment rollback, commit and separate-process revocation checks. The HTTP and worker test passed with Redis and PostgreSQL. The original no-replacement test used authz v0.3.0. A second run selected an unpublished archive of `4ef7777` through a local file proxy. The standalone quick start, legacy consumers and generated HTTP and Redis worker tests passed with no module replacements. The file proxy supplied only the authz archive. That run used a framework dependency catalog selecting v0.3.0.

The framework authorization integration test also ran the generated policy before adding domain rules. Equal, different and empty IDs all returned `authz.ErrDenied`. A canceled context returned `context.Canceled`. The Atlas packages and workflow documentation checks passed. The [article evaluation](../../internal/atlas/eval/evaluations/authorize_article_edits/evaluation.yaml) links the existing ownership scenario to a [behavior probe](../../internal/atlas/eval/article_authorization_probe.go). The verifier accepted the scenario and rejected a compiling variant that allowed the same owner to edit across workspaces. The coverage catalog includes the evaluation under `architecture.authorization`. The live paired provider check was still open when this candidate check ran.

The public authorization guide on docs branch `docs/authorization-verified-cli` commit `101f6b5` uses the published `goforj.dev/forj@v0.59.0` command. The ownership and two-session permission tests passed in fresh Projects with that CLI and no replacements. The documentation build passed and the link audit checked 195 rendered pages.

### PostgreSQL scale run

The [v0.3.0 workload](https://github.com/goforj/authz/blob/v0.3.0/examples/integrations/administration/scale_test.go) passed in 121 seconds on an Apple M4 Max with Go 1.27.0 and PostgreSQL 16.16 in a local container. The database pool used 32 connections. The long profile issues 65,536 reads from 128 workers and performs 128 grant and revoke pairs in mixed cases. It tests 1,000 users, 100,000 users and one million users in one tenant, then one million users in 1,000 tenants. It also requests all one million memberships in each largest dataset.

Run against a disposable PostgreSQL database from `authz/examples/integrations`, with `AUTHZ_POSTGRES_DSN` set for that database.

```sh
AUTHZ_SCALE=long go test -mod=readonly -count=1 -v -timeout=20m -run '^TestScale$' ./administration
```

| One-million-user case | Tenants | Reads per second | p50 | p95 | p99 | SQL calls per read |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Raw SQL, skewed keys | 1 | 10,448 | 10.89 ms | 18.99 ms | 24.67 ms | 6.000 |
| Native ORM, skewed keys | 1 | 29,129 | 3.33 ms | 8.11 ms | 11.26 ms | 2.000 |
| Checked cache, prewarmed keys | 1 | 462,350 | 0.27 ms | 0.40 ms | 0.49 ms | 0.028 |
| Checked cache, mixed reads and peer writes | 1 | 68,868 | 0.71 ms | 2.09 ms | 2.83 ms | 0.378 |
| Checked cache, prewarmed keys | 1,000 | 55,449 | 1.28 ms | 3.68 ms | 5.68 ms | 0.817 |
| Checked cache, mixed reads and peer writes | 1,000 | 36,962 | 1.70 ms | 5.71 ms | 10.39 ms | 1.259 |

The checked cache avoided membership queries on every prewarmed read. Revision checks still ran. Mixed cases avoided membership queries on 74.12% of reads in one tenant and 79.94% of reads across 1,000 tenants. The slowest first check after a revocation committed took 4.14 ms in one tenant and 16.49 ms across 1,000 tenants. Those checks denied access on their first lookup. The sweep used single-writer mode, retained 65,536 cache keys, and measured about 25.4 MiB and 28.1 MiB of additional live Go heap after collection. Both adapters loaded two assignment rows in one query for a two-member edit. The workload enforces query, returned-row, hit-rate, and cache-size budgets. The timings are one host's results and exclude HTTP and authentication.

### Common workload across storage modes

The authz branch `test/authorization-application-load` at `99960bd` extends the long run with a static application directory and a memory store with and without a checked cache. The full run passed in 171 seconds. Every reader checked an allowed read and a denied write. The measured operations include scope and subject resolution. They exclude seeding, HTTP transport and application database writes.

The memory store rejects a one-million-member scope because its encoded snapshot exceeds 4 MiB. The test verified that the rejected batch left revision zero with no roles or assignments. One million members across 1,000 tenants fit. Both persistent cache sweeps retained exactly 65,536 keys after one million distinct lookups.

The following results use the same skewed sequence of 65,536 lookups across 1,000 tenants with 128 workers. In this run, caching a memory store increased latency and reduced throughput. The checked ORM cache reduced SQL traffic and improved both throughput and p99. The SQL directory cache reduced traffic but had a higher p99.

| Mode | Reads per second | p99 | Bytes per read | SQL calls per read | Effective hits |
| --- | ---: | ---: | ---: | ---: | ---: |
| Static catalog | 16,798,180 | 375 ns | 2 | 0.000 | No cache |
| Memory | 10,398,207 | 1.167 µs | 2 | 0.000 | No cache |
| Memory with checked cache | 668,288 | 3.72 ms | 5,357 | 0.000 | 80.03% |
| SQL | 9,877 | 30.50 ms | 15,662 | 6.000 | No cache |
| ORM | 17,548 | 32.99 ms | 9,238 | 2.791 | No cache |
| SQL with directory cache | 10,228 | 128.16 ms | 5,315 | 2.000 | 80.00% |
| ORM with directory cache | 32,002 | 19.84 ms | 6,324 | 1.764 | 80.00% |
| ORM with checked per-user cache | 51,184 | 9.96 ms | 3,507 | 1.174 | 80.03% |

### SQL graph reuse in the local candidate

The candidate shares the role graph lookup between SQL and ORM. Each direct lookup checks the primary revision and the requested subject's assignments. The store retains up to 1,024 compiled graphs. An entry must match the scope and revision. A collision causes a fresh load. Each restored dataset needs fresh stores and a fresh shared cache namespace because a restore can reuse revision numbers.

Five alternating pairs used the same PostgreSQL instance, one million users across 1,000 tenants, 128 workers and 65,536 skewed checks per case. The baseline included the workload extension at `99960bd`. The candidate kept the 1,024-slot graph cache. These medians apply to authorization lookups.

| Mode | Reads per second | p99 | SQL calls per read | Bytes per read |
| --- | ---: | ---: | ---: | ---: |
| SQL baseline | 10,377 | 26.35 ms | 6.000 | 15,709 |
| SQL with graph reuse | 24,613 | 19.51 ms | 2.368 | 5,558 |
| SQL with directory cache | 30,338 | 19.12 ms | 2.000 | 5,320 |
| SQL with directory cache and graph reuse | 38,299 | 16.23 ms | 1.476 | 3,857 |

The 256-slot experiment reduced SQL traffic but increased median p99. The 1,024-slot experiment reduced p99 for both modes. A separate full-matrix run reported 128.16 ms for the original directory cache. The paired runs recorded lower latency. Use the paired results for comparisons and the full runs to check query, cache and revocation budgets.

The first full run failed the two-query budget after the benchmark truncated the database and reused a SQL store with graphs from a prior dataset. The revised fixture creates a new store for each dataset. The full run passed in 160 seconds, with two queries per direct SQL lookup in all three single-tenant datasets. Both million-key sweeps retained 65,536 keys. Across 1,000 tenants the checked SQL cache handled 45,796 checks per second at 11.72 ms p99 and 1.185 SQL calls per check.

The mixed cases checked revocation after each committed removal. Every check denied access. The slowest post-removal check took 13.96 ms for SQL and 202.24 ms for ORM in the 1,000-tenant case. The latter is a latency outlier in this run. The result measures the time to return a fresh decision after commit.

### Database connection waits under concurrent edits

The mixed workload assigns and removes a temporary role 128 times through an independent store. After each removal, the reader asks for the subject's current grants. All checks denied access. In five repeats the longest ORM check reached 203.68 ms once. The blocking profile showed substantial time waiting for database connections. It does not identify a cause for an individual slow request.

The scale test at `beb6deb` records the connection pool's wait count and total wait time. Five runs at each pool size used 128 readers, 65,536 checks and 1,000 tenants with one million members. These are medians for this local PostgreSQL instance. The 16- and 64-connection experiments changed only the test pool. The benchmark retains its 32-connection baseline.

| Connections | SQL reads per second | SQL p99 | ORM reads per second | ORM p99 |
| ---: | ---: | ---: | ---: | ---: |
| 16 | 33,911 | 13.85 ms | 30,994 | 13.68 ms |
| 32 | 29,591 | 17.99 ms | 29,587 | 14.60 ms |
| 64 | 22,430 | 180.07 ms | 24,139 | 167.70 ms |

The larger pool reduced the number of waits. It also increased p99 and reduced throughput in this environment. These results depend on database capacity and concurrent demand.

### Profile of the checked cache across 1,000 tenants

The allocation profile attributed 84.9% of allocated bytes to the ORM revision lookup, including its query and database driver. Five paired runs alternated the current indexed lookup with an experimental scalar maximum on the same PostgreSQL instance. Each run used 65,536 reads and 128 workers against one million stored users. Both variants had a 100% membership hit rate.

| Median across five runs | Reads per second | p99 | Bytes per read | Allocations per read | SQL calls per read |
| --- | ---: | ---: | ---: | ---: | ---: |
| Ordered first revision | 56,848 | 5.10 ms | 2,126 | 36 | 0.815 |
| Scalar maximum | 61,319 | 5.57 ms | 1,917 | 37 | 0.829 |

The scalar lookup allocated fewer bytes and had a higher median p99. Throughput varied considerably across runs. The adapter keeps the indexed lookup. To profile the current path, use the same PostgreSQL setup as above and select the checked hot case.

```sh
AUTHZ_SCALE=long go test -mod=readonly -count=1 -v \
  -run '^TestScale$/^1000000-users-1000-tenants$/^orm-local-checked-hot$' \
  -cpuprofile cpu.out -memprofile memory.out ./administration
go tool pprof -top -alloc_space memory.out
```

### Other measured paths

- The [generated App benchmark](../../internal/forj/testdata/authorization/portal_test.go.txt) compares an authenticated baseline with a permission gate in the same test server. In 500 iterations per case on the same Mac, the baseline took 56.9 µs per request and 218 allocations. The permission gate took 76.0 µs and 266 allocations. Both values include the test client and authentication. Run it through `TestAuthorizationProject`.
- The [standalone benchmarks](https://github.com/goforj/authz/blob/v0.3.0/benchmark_test.go) isolate compiled permission checks from membership lookup and transport. A separate GM5 comparison executed all 35 Casbin call sites and matched 9,328 decisions per database on SQLite, MySQL, and MariaDB. The GM5 replay tests a migration candidate under GM5's rules. The [optional Casbin example](https://github.com/goforj/authz/tree/v0.3.0/examples/integrations/casbin) remains in its own integration module.

Run the framework checks on the branch containing the fixture.

```sh
go test -tags integration -count=1 -run '^TestAuthorization(Project|Loading|CustomIdentity)$' ./internal/forj
go test -tags integration -count=1 -run '^TestArticleAuthorization$' ./internal/scenarios
```

### Initial standalone experiment

The [standalone checkout at a0f0787](https://github.com/goforj/authz/tree/a0f07875cfe924fce2b216b494bd46e0fa3be865) includes the memory engine, detached catalogs, effective grants, typed policies, HTTP middleware and an optional cache integration. The library requires Go 1.24 and has no external dependencies. The integrations module requires Go 1.27. Only the SQLite administration example needs cgo.

- **Core.** Local race tests covered 198 of 198 library statements. The independent set comparison, concurrent publication tests and bitset boundary checks passed. Three deliberately broken copies failed their checks for unknown permissions, tenant isolation and revision isolation.
- **Shared state.** The SQLite example commits catalog or membership changes with an audit record. The two-process test uses Redis and a delayed grant write. A separate clean consumer exercised the published commit without replacements. The tests also cover expiry, connection failure, conflicting edits, delegation limits and audit rollback.
- **Performance.** The in-memory permission lookup and effective-set membership tests require zero allocations. The serial lookup benchmark exercises sparse and dense catalogs. The parallel benchmark exercises publication under load. These checks exclude time spent resolving identity, fetching revisions, fetching cache values and loading records.
- **Limits.** Versioned grant reads require a current revision from the application. A fresh cache entry cannot protect an already authorized write against a concurrent change. Strong write consistency still needs an application transaction or revision condition. The example uses one SQLite row per organization and provides no production schema, audit retention policy or administration UI.
- **Separate work.** The framework generator, Atlas workflows, full application visibility checks for list and bulk operations, and tagged publication remain separate. Verify current [CI for this revision](https://github.com/goforj/authz/actions/runs/48897044395) before release.

## What a finished library lets someone do

A Go developer can define two roles, grant a permission and check it without a database, framework, configuration file or background process. A team with an existing identity system can add an ownership check without adopting a new user model. An application with a role editor can update grants under load and explain when revocation takes effect.

Build these three workflows in order. Keep the first one on the first screen of the README. A developer should be able to remove the last two without changing how the first works.

| Deliverable | Owner | Completion boundary |
| --- | --- | --- |
| Standalone library | Sibling `authz` | Typed permission and role keys, immutable catalogs, safe in-process replacement, typed policies, tests, executable examples and documentation |
| Application integrations | Sibling examples and optional modules | Standard HTTP, existing `auth` principal, custom actor, runtime editor and a scoped Casbin interoperability example |
| GoForj experience | Framework, Atlas and public docs | Opt-in wiring, route declarations, policy generation, runnable scenario and upgrade checks |
| Distributed administration | Application or separately scoped provider | Durable role and membership edits, cross-process invalidation, audit retention and a tested freshness guarantee |

Complete the first two before proposing a standalone release. Finish the third before describing GoForj as having built-in authorization. Show the fourth through a reference application before offering distributed guarantees. No core SQL schema, global singleton, policy language, implicit administrator, wildcard matching, role hierarchy or automatic query rewriting in the initial API. Existing Casbin users can retain richer semantics through explicit integration.

## 1. Prove the API with consumer code

Build the examples as external packages first. Give each a positive and negative case, including a check that a denied operation leaves state unchanged.

| Consumer | Exercise | Acceptance check |
| --- | --- | --- |
| Small CLI | Declare roles in Go, then check a permission with a slice of roles | One constructor and one lookup. No context, actor interface, auth import, registration or I/O required. |
| Device service | Bind a typed method to a verified principal and expose a button decision | The same rule protects the write. Passing a different resource type fails to compile. |
| Organization app | Use a custom member type, two organizations, an editable role and an owner restriction | Identically named roles can grant different permissions. The other organization never gains access. |
| Background worker | Execute the same operation for a verified job actor | Revocation after enqueue prevents the write. No request or fabricated session is needed. |
| Existing RBAC application | Use a configured enforcer in a policy and exercise a real denial and backend error | No engine types in the root API. Document incompatible features explicitly. |

Use `New(Catalog)` and `Allows(roles, permission)` as the initial vocabulary. Put the static example first. Try `Bind`, `Require` and `Can` against direct method calls in the service and worker. Keep the helpers if they centralize identity and error handling without requiring a second policy implementation. Avoid parallel families of synonyms. Add helpers for multiple permissions only when examples show a need and define empty-input behavior first.

**Exit check.** Compile all consumers against a candidate module. Review the entire exported API with `go doc`. Keep a short record of each exported name, which example uses it and its zero-value behavior. Verify a consumer importing only the core pulls in only the standard library and the module itself. Trial Go 1.24 as a baseline against the actual implementation. Record the lowest tested version and isolate higher adapter requirements.

## 2. Specify the decision before optimizing it

Use an independent reference implementation with plain sets. Run the same table tests and generated inputs against each candidate representation. Compare every result with the reference after edits as well as initial construction.

| Case | Required behavior |
| --- | --- |
| Empty catalog, empty role set, unrecognized permission, no matching grant | No access. An empty catalog is a valid way to revoke all grants. |
| Several roles, repeated roles or repeated grants | Union of known grants. Repetition never increases authority. Unknown roles grant nothing. |
| Invalid definitions | Reject empty or whitespace-padded keys, invalid UTF-8, control characters, duplicate declarations and dangling grants. Keep matching exact and case-sensitive. Detect duplicate keys before decoding into a map. |
| Existing permission removed | Reject the update while grants reference it. Removal in a complete valid revision takes effect on publication. |
| Zero-value reader or rule | Never grant. A missing required collaborator is a construction error. An uninitialized rule cannot report success. |
| Caller changes inputs or returned data | Published state remains unchanged. Copy nested mutable values. Document that callers cannot mutate inputs during a call. Return deterministic catalog listings. |
| Policy returns an error | Only a nil result permits the operation. Preserve wrapped denial classification. An error tree containing an operational failure must propagate that failure through Can. |
| Missing principal or canceled work | Skip the policy for missing identity. Return cancellation for an already canceled operation with an actor. Forward the caller context to all I/O. |

Validate catalog size before allocating compiled structures. Measure long keys, sparse grants, large role counts and malformed imports. Document supported limits and reject oversized editor inputs before decoding. Test boundaries at 0, 1, 63, 64, 65, 127, 128 and 129 permissions and after key reordering. A zero-valued missing index must never alias the first permission.

**Exit check.** Fuzz catalog validation, role unions, key changes and error classification. Retain regressions as deterministic tests. Demonstrate that deliberately granting unknown keys or dropping the tenant check fails the appropriate test.

## 3. Make live edits predictable

Publish one fully validated catalog at a time. Prototype replacement on the existing reader with an expected revision. Keep revisions local to that reader unless the application supplies durable versions. Reject conflicting writers, preserve the prior revision on failure and expose the successful revision. Serialize writes away from the read path. A single read observes one complete revision. In-flight reads may finish on the prior snapshot. A new lookup started after successful replacement sees the new one.

For a batch of UI checks, evaluate all requested permissions against one snapshot. If applications need a public snapshot handle, document that retaining it also retains old grants and memory. Never reuse it to authorize a later mutation.

| Change | Responsibility | Test |
| --- | --- | --- |
| Role loses rename permission | Catalog publisher | Warm the reader, replace grants and retry with the same roles. The next lookup denies. |
| Member loses a role | Application membership resolver | Keep the catalog unchanged. Resolve membership again and deny even with an unexpired session. |
| Role deleted and recreated | Application storage and editor | Never reuse a deleted role ID while stale assignments exist. A new role with the same label cannot revive old access. |
| Two administrators edit concurrently | Editor and publisher | Exactly one write using the same expected revision succeeds. The loser reloads and reviews the conflict. |
| Scope changes or tenant catalog disappears | Application resolver | Reject absent or mismatched scopes. Never use another tenant's catalog as a fallback. |
| Database commit succeeds, publication fails | Durable integration | Mark stale, stop sensitive operations and reload the authoritative revision. A retry cannot duplicate the edit. |
| Notification lost or process restarts | Distributed integration | Bound staleness, reconcile missed revisions and verify denial on both replicas. Never report immediate revocation based on message delivery alone. |

Keep durable and memory-only write paths distinct. A durable editor validates grants, delegation authority and the expected revision in the write transaction, records the audit entry and commits before publishing. For operations requiring immediate revocation, check the authoritative revision and membership in the protected transaction or use an equivalent enforced write condition. A snapshot alone cannot close that race.

**Exit check.** Under the race detector, alternate disjoint catalogs while readers perform batch decisions. Assert no impossible mixtures, stale writer success or reader mutation. Exercise repeated replacement under a heap profile. Verify old snapshots become collectible once callers release them. Test real persistence and two running processes before documenting distributed support.

## 4. Test the authorization boundary

Use the [OWASP authorization guidance](https://cheatsheetseries.owasp.org/cheatsheets/Authorization_Cheat_Sheet.html) to review the example applications. The library evaluates supplied facts. Applications establish identity, scope, target data and freshness.

- Derive identity from verified credentials. Resolve membership for the selected organization. Load targets within that organization. Exercise forged owner fields, cross-tenant IDs and a missing membership.
- Check detail, update, bulk actions, search, exports, counts and audit visibility. Apply visibility constraints before pagination. Define whether a bulk operation is atomic and prove denied items cannot change.
- Exercise direct requests despite hidden UI controls. Compare the complete response for a concealed resource and an absent one. Confirm operational errors never expose internal policy details.
- Protect grant editing separately. Test self-promotion, granting a role that conveys more authority than the editor can delegate, editing one's own role indirectly and stale revision replay. A permission to use a feature does not imply permission to delegate it.
- Keep decision diagnostics opt-in. Include a stable reason code, action and catalog revision in the application example. Keep raw records, session IDs, credentials and personal data out of errors, metric labels and default logs. Test a failing audit sink according to the documented write policy.

**Exit check.** Run one end-to-end scenario with two tenants, a legitimate owner, a same-tenant non-owner and a revoked editor. Assert both response and persistent state after each attempted mutation. Record any guarantees delegated to the host application.

## 5. Choose the representation with measurements

Check in benchmarks and fixtures alongside the implementation. Compare sets and bitsets on identical validated inputs. Include direct Go policy calls as a baseline. Measure permission checks separately from principal extraction, policy evaluation, membership loading and HTTP. Compare with a Casbin adapter only where the models and decisions match.

| Dimension | Cases |
| --- | --- |
| Catalog | 8, 256 and 4,096 permissions, sparse and dense grants, one large catalog and many small tenants |
| Lookup | First and last hit, known miss, unknown key, 0, 1, 3 and 32 assigned roles |
| Concurrency | Serial, parallel and sustained reads during replacement |
| Writes | Build, invalid replacement, publish, peak live memory and retained memory after churn |

Target zero allocations for the ordinary in-memory lookup with caller-owned roles. Enforce that target with an allocation test on supported builds. Record CPU, toolchain, revision, fixture, commands and repeated samples. Compare timing with benchstat on comparable hardware. Keep machine-specific nanosecond results out of pass criteria. Measure tail latency with a separate workload if publishing percentiles.

**Exit check.** Choose the simplest representation that meets the measured workload. Record the CPU and memory tradeoff for sparse catalogs. Keep the earlier disposable measurements labeled exploratory until the checked-in suite reproduces them.

## 6. Finish the standalone experience

- Ship complete, runnable examples for static roles, a typed ownership policy, a custom identity, a scoped editor, HTTP, a worker and Casbin. Use one source for the programs, verified output and generated README excerpts. Include a test showing how a caller handles a storage outage.
- Keep the root package independent of GoForj auth and Casbin. Start with a Casbin example. Add a reusable optional adapter only if two consumers need the same translation. Test the actual engine and any advertised backend. Preserve caller ownership of connections and shutdown.
- Document setup, errors, matching, concurrency, assignment freshness, persistence limits and migration from direct membership checks. Include a compact API index, verified anchors and a working first example. Generate badges and artwork from authoritative sources. Check the rendered README at narrow and wide widths.
- Run formatting, vet, unit tests, race tests, examples and generated-file checks in every relevant module. Require exactly 100% unit statement coverage for library code using raw statement counts. Measure integration coverage separately. Exercise each validation branch. Check dependency vulnerabilities and minimum Go compatibility. Regenerate twice and verify no drift.

**Exit check.** Install candidate archives into a clean external module with the workspace disabled and no local replacements. Run the README quick start and optional consumers. Review exported API changes, config defaults, data formats, operational changes and minimum Go requirements separately. Retain the exact revision, commands, outputs and known limits.

## 7. Finish GoForj integration and publication separately

1. Verify the actual principal contract selected by the rendered Project. Test the existing account layout and a custom account adapter. Keep standalone use independent of the Auth component.
2. Prototype an opt-in policy generator under the owning domain and App wiring. Preserve user edits on regeneration. Test an explicitly public route, an authenticated route and a permission-protected route. Fail construction for an unclassified route in an opted-in protected group. Keep record checks in the service.
3. Update framework templates, applicable dependency pins, Atlas guidance, executable scenarios and generated docs together. Render under `/tmp`. Validate a minimal App, a multi-App Project and the largest supported composition. Verify upgrades leave existing Apps unchanged unless they opt in.
4. For an authorized release, verify CI and security results on the exact commit, repository settings, module inventory and tag targets. Publish prerequisites in dependency order. Verify each public version through a fresh module cache with normal checksum checks and no replacements. Confirm site generation and links independently.

**Exit check.** Track standalone readiness, framework readiness, distributed guarantees and publication as separate results. Attach evidence to each. A passing core benchmark says nothing about the correctness of a generated App or the availability of a module version.

### December 24 release verification

Authz v0.3.1 publishes source `4a0a073b605910e07a693069055213581e08dcd1`. Its tag CI passed. Fresh public-proxy consumers verified the root module on Go 1.24.13 and the ORM adapter on Go 1.27.0 with normal checksum verification and no replacements. The adapter remains at v0.1.0 because its source and API did not change.

The development CLI emitted Projects selecting published GoForj v0.61.0, authz v0.3.1, ormrbac v0.1.0, ORM v0.7.0 and Cache v0.10.2. The generated API and worker, six loading combinations, custom identity App and PostgreSQL/Redis distributed fixture passed. Two renders preserved user files. The render-warm generator also produced identical module files on repeated generation. These checks verify published runtime modules. They do not claim that the unreleased CLI pin update is published.

The long PostgreSQL workload passed in 128 seconds on an Apple M4 Max with Go 1.27.0 and PostgreSQL 16.16. It exercised 1,000, 100,000 and one million users, including one million users across 1,000 tenants. Every read included a denied operation. Query, returned-row, cache-size and revocation budgets passed. Other generated fixture checks ran concurrently, so use this run as a release regression check rather than a timing comparison with the historical isolated measurements.

The live evaluation first exposed a preparation error because its private telemetry directory affected the shared-base identity. The preparer now excludes that private path while retaining material configuration checks. The first paired provider trial also exposed an unstated verifier requirement for a particular error on an invalid index. Verifier `authorize-article-edits/v2` accepts any error for an out-of-range index, still requires `authz.ErrDenied` for an inaccessible stored draft and still requires unchanged drafts and audit events on every failure. Calibration accepted the original implementation and an alternate bounds error, then rejected six compiling mutants. Results from the older verifier remain a separate measurement cohort.

The PostgreSQL maximum render case previously enabled Demo App, whose resource defaults select MySQL. It now omits that MySQL-only example. A regression test checks the resolved database driver as well as component flags for both maximum cases.

The fresh v2 comparison used Codex 0.180.0, model `gpt-6.1-sol` and framework runner source `5faab368`. All three pairs comparing `agents-skills` with `atlas` completed. Both profiles passed ownership boundaries, compilation, Wire parity, formatting, documentation and the behavioral probe in every pair. That gives six passing Apps with no control-only, treatment-only, both-failed or unpaired behavioral result. This small sample shows no measured advantage for Atlas MCP. The local backend leaves workflow generation and inspection observations ineligible and cannot establish isolated workflow conformance. All six retained attempt manifests passed authentication. The earlier v1 cohort contains three completed pairs with one false behavioral rejection caused by the unstated bounds-error requirement. It is not combined with the v2 results.
