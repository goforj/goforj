# Authorization library delivery plan

Proposed scope, December 11, 2026. The [design and experiments](authorization-library-design.md) establish feasibility. The milestones describe acceptance criteria. The implementation record distinguishes completed checks from remaining work.

## Implementation record

The development branches now cover standalone rules, persistent role administration and opt-in framework generation. See the [library change](https://github.com/goforj/authz/pull/2), [framework change](https://github.com/goforj/goforj/pull/434) and [guide](https://github.com/goforj/docs/pull/195). The work remains untagged.

- The Go 1.24 root stays dependency-free. `rbac` supports scoped roles, inheritance, conditional edits and audit history. Applications using the former `authzadmin` package must change the import and qualifiers to `rbac`. Existing SQL data and audit history stay in place. The Go 1.27 ORM module uses the existing seven tables and supports transactions shared with account provisioning.
- The [App provider](../../templates/app/rbac.go.tmpl) defaults to one active member at a time. `rbac.NewCached` also supports all assignments in a scope on first use or explicit scopes at startup. The default checks the primary revision. Requests in the same scope can share a query that starts after they arrive. Only a coordinated writer can skip that check safely.
- The [generated Project tests](../../internal/forj/authorization_integration_test.go) cover an API and worker, sign-in, a role transfer between two active sessions, a revision-checked role editor and all three loading modes. The [ownership scenario](../../internal/scenarios/specs/article-authorization.yaml) works without role storage. The application owns identity resolution, record visibility, delegation limits and audit retention.
- Use the [scale workload](https://github.com/goforj/authz/blob/4967ab8dde1236ec3f0e97585bda323cfd442422/examples/integrations/administration/scale_test.go) to compare a million stored users in one scope and across 1,000 scopes. The two-member edit checks that both adapters read only the affected assignments. Workload throughput depends on the database, worker count and mix of active users.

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
