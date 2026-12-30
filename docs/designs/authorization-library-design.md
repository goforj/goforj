# Authorization for Go applications

GoForj's authorization components use `github.com/goforj/authz` for compiled grants and typed policies. The optional `authz/rbac` store manages revisioned roles and assignments. The separate `authz/rbac/ormrbac` module persists that state through GoForj ORM. The [delivery record](authorization-delivery-plan.md#implementation-record) lists the pinned versions, test results, and open requirements.

## Current design

- Applications own identity, workspace resolution, business rules, and filtering. Static grants and ownership policies need no role database. An app can supply its own resolver or use GoForj Auth's verified account.
- Apps opt in to `authorization` for policies and route declarations. `rbac` adds the provider and a Project-owned migration. The route declarations classify access with `grants.Public()`, `grants.Authenticated()`, and `grants.Require(...)`. The declared mount rejects missing rules. `forj make:policy` generates a policy that denies access until the app implements it.
- Persistent stores use the same seven revisioned tables in SQL and ORM. Use `ormrbac.New(tx)` when account creation and role assignment must commit together. Keep transaction-bound grants out of shared caches.
- The generated provider loads one user's memberships at a time and checks the primary revision. Edits commit before another lookup can observe them. A decision already in flight can finish on its earlier revision. Condition a sensitive database write on the revision used to authorize it. The report fixture retries after a failed revision predicate and rolls back the first audit row with the business transaction. Its PostgreSQL READ COMMITTED guarantee applies at the conditional statement's snapshot. An edit committed after that snapshot can overlap the transaction.
- The published source import changed from `authzadmin` to `rbac` in v0.3.0. The [upgrade guidance](https://github.com/goforj/authz/blob/v0.3.0/docs/administration.md#move-from-authzadmin) describes the import change and storage migration separately. The final package layout uses `rbac` and the separate `rbac/ormrbac` module. Applications using the old import migrate to `rbac`. The generated Project still selects v0.3.0.

The following sections retain the original December 11 proposal and measurements. Read the [implementation record](authorization-delivery-plan.md#implementation-record) for current behavior.

## Start with one decision

A signed-in customer wants to rename a device. The service has loaded the device and needs to check ownership. A page also needs to know whether to show the rename button. Both callers should use the same rule.

Keep authentication in `auth`. Its verified principal carries an account ID and session ID. A sibling library, provisionally `authz`, should let an application bind its own actor lookup to a typed Go function. The application owns the rule. A standalone server can use its own identity type without importing GoForj auth, an ORM, or a router.

This proposed example belongs in the devices package of a single-tenant app. Bind the rule once during construction.

```go
rename := authz.Bind(auth.FromContext, func(ctx context.Context, actor auth.Principal, d Device) error {
    if actor.AccountID != d.OwnerID {
        return authz.ErrDenied
    }
    return nil
})
```

Pass the bound rule into the service. Check the stored device before writing.

```go
if err := s.rename.Require(ctx, device); err != nil {
    return err
}
return s.devices.Rename(ctx, device.ID, name)
```

If ownership can change concurrently, condition the write on the checked owner or version, or load and check the record under the same transaction lock. Treat a failed condition as a conflict or recheck. A prior decision alone cannot protect a later write.

For the detail response, use the same rule.

```go
canRename, err := s.rename.Can(ctx, device)
if err != nil {
    return DeviceView{}, err
}
return DeviceView{Device: device, CanRename: canRename}, nil
```

The browser can use `canRename` to render a button. The service checks every mutation even when the browser already has a decision.

## Keep the core small

Proposed signatures, with the actor type inferred from the resolver and the target type inferred from the policy.

```go
func Bind[A, T any](resolve func(context.Context) (A, bool), check func(context.Context, A, T) error) Rule[T]
func (r Rule[T]) Require(ctx context.Context, target T) error
func (r Rule[T]) Can(ctx context.Context, target T) (bool, error)
```

The resolver reads an already verified identity. Do database work inside the policy where errors can propagate. Use a named function or method when a rule needs repositories. A method such as `policy.Rename(ctx, actor, device)` can also be called directly by a worker with an explicitly verified actor. For a queued user operation, reload the relevant account, membership and target at execution time. Never manufacture a browser session for a worker.

| Outcome | Require | Can | Default HTTP mapping for Require |
| --- | --- | --- | --- |
| No verified identity | ErrUnauthenticated, skip policy | false, nil | 401 |
| Policy permits | nil | true, nil | Continue |
| Policy refuses | ErrDenied | false, nil | 403 |
| Policy conceals a private record | ErrHidden | false, nil | 404, identical to absent record |
| Lookup or engine fails | Original error | false, error | Opaque server error, preserve cancellation handling |

Keep transport mapping in adapters. Recognize wrapped denials and preserve unexpected errors. Do not turn a mixed operational failure and denial into an ordinary refusal. Fail at construction for missing dependencies. Keep the bound rule immutable and never allow a zero value to grant access. Public routes are explicit. Defer guest-aware policies until a real use case establishes their contract.

A helper library earns its place through consistent error handling, integration and tests. If callers already have the actor and need only one ownership comparison, an ordinary Go function is sufficient.

## What GM5 adds

GM5 uses Casbin v2.123.0 and the GORM adapter v3.36.0. Its resource catalog connects role administration, seeds, route checks, audit visibility and frontend navigation. The useful abstraction is a named permission such as `device:write`. A role groups permissions. A policy decides whether a particular device may change.

| Local source in gm5 | Implication for the library |
| --- | --- |
| `internal/permission/enforcer.go` | Keep stable resource and action keys with display labels. Its matcher uses exact equality despite the wildcard comment. Define exact matching as the default. |
| `internal/permission/middleware.go` | A user with a role passes an unmapped route. Attach permissions at registration and reject unclassified routes inside a protected group during construction. |
| `internal/permission/seed_roles_cmd.go` and `controller.go` | Seeds and live role edits need distinct ownership. Replace a role's grants atomically and reject unknown keys before writing. |
| `internal/user/controller.go` and `frontend/src/core/PermissionService.ts` | Return effective decisions for requested keys. Reading raw role rows can disagree with overrides or inherited grants. |
| `internal/auditlog/controller.go` | Visibility also matters outside route middleware. Apply scope before querying, counting or paginating data. |

GM5 has an administrator shortcut in middleware. Make elevated access an explicit policy choice, including its scope. A tenant boundary must hold for every role unless a separate cross-tenant operation is deliberately authorized.

## Define roles and permissions in memory

Ship an in-memory engine as the default. Developers can define their own vocabulary in Go. Applications with a role editor can build the same definitions from data at runtime. The library supplies no privileged role names. A permission has an effect only where application code checks it.

This proposed startup code defines two roles for an app with one shared catalog. The catalog describes what each role grants. It contains no users.

```go
const (
    DeviceRead   authz.Permission = "device:read"
    DeviceRename authz.Permission = "device:rename"
    Viewer       authz.Role       = "viewer"
    Operator     authz.Role       = "operator"
)

access, err := authz.New(authz.Catalog{
    Permissions: []authz.Permission{DeviceRead, DeviceRename},
    Roles: map[authz.Role][]authz.Permission{
        Viewer:   {DeviceRead},
        Operator: {DeviceRead, DeviceRename},
    },
})
```

Return construction errors from the provider. Explicit permissions let the compiler for the catalog reject typos in role grants and let an editor list permissions that no role has yet. Names are exact and case-sensitive. Validate empty keys, duplicate definitions and references to unknown permissions before publication. Detect duplicate role IDs in imported rows before converting to a map. Multiple roles grant the union of their permissions. An unknown role contributes nothing. An unknown permission always fails the check.

### Resolve membership once

The application decides how it assigns roles. A small app can keep assignments in memory. An existing app can load roles with its membership query. Resolve them once for the verified account and active organization, then reuse that result across checks in the same operation. Never accept a list of roles from the request body. For the shared catalog above, an ordinary check is `access.Allows(member.Roles, DeviceRead)`.

A typed policy combines grants with application data already in memory. Here the app's resolver supplies a verified, organization-specific Member. Its lookup must propagate any storage failure before evaluating this rule.

```go
// Rename requires ownership and a rename grant in the same organization.
func (p Policy) Rename(ctx context.Context, member Member, d Device) error {
    if member.OrganizationID != d.OrganizationID || member.AccountID != d.OwnerID {
        return authz.ErrDenied
    }
    if !p.access.Allows(member.Roles, DeviceRename) {
        return authz.ErrDenied
    }
    return nil
}
```

An app can grant the same permission to a custom role without editing the policy. A different policy might require a draft state, an approval threshold or a time window. Keep these conditions in ordinary Go. A policy that needs fresh data can take an injected repository and return its error. Keep the pure in-memory lookup boolean. Keep the error channel on policies and external providers.

### Allow live edits without a database on every check

1. Let authorized administrators create roles, change grants and assign members. Allow custom permission keys for app-defined operations such as access to a new report. Keep executable policy code under developer control. Use stable IDs and separate editable labels. Prevent editors from delegating privileges beyond their authority.
2. Build an immutable snapshot from the catalog. A candidate implementation maps each permission to a bit position and each role to a bitset. Keep these positions private to the snapshot. Persist only stable keys. Avoid a precomputed grant set per user.
3. For an edit, validate a complete replacement before publication. Serialize writers or check an expected revision to prevent lost edits. When persistence is enabled, commit the change and audit record first. Publish with one atomic pointer swap. A failed validation or commit leaves the previous snapshot intact. Memory-only changes disappear on restart.
4. Pin one snapshot per decision. Reuse a snapshot for a batch of UI checks. Never mix bit positions from different revisions. A later check reads the latest published snapshot. Refresh membership separately when assignments change. Removing a user's role cannot be fixed by rebuilding the grant catalog alone.
5. If organizations can redefine the same role differently, select a catalog by verified organization before checking roles. Reject missing scopes. A shared catalog is appropriate only when role meanings are identical across organizations. For replicated apps, track revision freshness for both grants and assignments. Use authoritative reads for operations requiring immediate revocation.

Keep storage and evaluation independent. Loading definitions from SQL at startup does not require querying SQL on every decision. Avoid storing final record decisions across requests because ownership, state and membership can change independently.

### Local lookup experiment

A disposable Go 1.27 benchmark on an Apple M4 Max used 256 named permissions, 32 roles with eight grants each and three already resolved roles per check. Each iteration loaded an atomic snapshot pointer, looked up a permission by string and tested the role bitsets. Medians across three 300 ms runs follow.

| Operation | Median time | Allocations |
| --- | ---: | ---: |
| First role grants | 11.94 ns | 0 |
| Third role grants | 22.83 ns | 0 |
| All three roles miss a known permission | 23.77 ns | 0 |
| Rebuild and publish the catalog | 5.78 µs | 41 (17,472 bytes) |

These are isolated measurements of a prototype. They exclude identity, membership lookup, record loading, policy execution, logging and transport. Tests covered an unknown key, empty membership, a rejected grant and retaining an older snapshot after replacement. Compare plain sets with bitsets across sparse and dense catalogs, parallel reads and concurrent edits before settling on a representation. No comparison with Casbin was measured.

### Where Casbin fits

Start with a runnable integration example for applications with existing Casbin rules, role inheritance or [tenant-specific roles](https://casbin.apache.org/docs/rbac-with-domains/). Keep Casbin models, string conversions and persistence dependencies out of the core. Accept a configured enforcer so the app can reuse its database and migration policy. Do not create tables or load an entire policy store merely to construct a CLI command.

- For GM5's three-part model, map account 7 to `user:7`, then pass resource and action separately. Preserve existing role names when adopting existing data.
- For a new scoped model, use distinct subject and role namespaces. Include the organization in both role membership and permission checks. Reject an empty scope. Never silently fall back to the unscoped model.
- Use a [synchronized enforcer](https://casbin.apache.org/docs/multi-threading/) for concurrent reads and edits. One process lock cannot update other replicas. Define a revocation deadline and test how [watchers](https://casbin.apache.org/docs/watchers/) and periodic reconciliation handle missed notifications. Refuse sensitive operations when freshness cannot be established.
- Keep management writes atomic, record the actor and scope, then publish changes after commit. Test failed writes, reloads and concurrent edits before promising live administration.

Do not start with a custom policy language, a global registry, wildcard grants or a universal administrator bypass. Avoid decision caching across requests until invalidation semantics are clear.

## What GoForj should include

1. **First protected action.** Provide an App-owned policy file under `internal/<domain>/`, constructor wiring, a protected route example and tests. Keep the existing account schema. A new app should need no role tables for ownership checks.
2. **Web integration.** Supply standard HTTP and GoForj web adapters for error mapping and permission middleware. Authenticate first. Validate route coverage within opted-in protected groups. Require object rules in the service so HTTP, jobs and commands share them. Follow [OWASP authorization guidance](https://cheatsheetseries.owasp.org/cheatsheets/Authorization_Cheat_Sheet.html) for default denial and per-request checks.
3. **Optional roles.** Provide the memory engine, application-defined catalogs, membership examples, test fixtures and a scoped Casbin example. Introduce persistent role management only with Project-owned migrations and explicit synchronization behavior. Keep a list of grantable permissions separate from the rules that depend on a specific record.
4. **Developer tools.** Prototype a policy generator that adds a typed stub which denies until implemented, plus allow and denial tests. Show declared route requirements in route inspection. Expose only requested decisions to the frontend. Add Atlas guidance when the command and wiring exist.

The local `auth/principal.go` and `auth/authweb/middleware.go` support the proposed identity lookup. The sibling `auth/docs/generated-projects.md` describes a prototype renderer. Verify the selected Project version actually installs the principal before generating this binding. Existing Projects with a different identity model can provide their own resolver.

## Evidence and next experiment

A disposable Go 1.27 test used the local auth checkout at `594a700` and GM5's Casbin v2.123.0 with an in-memory synchronized enforcer. Type inference worked for a bound device rule. The test covered a missing principal, a permitted owner, another owner, the same user in a different tenant, a simulated policy error and revocation in one process. It used a synthetic principal and a new scoped model. It did not run GM5, exercise browser login, persist roles or measure replica convergence.

Before freezing the API, build two complete examples. The first should use only Go and an ownership rule. The second should use the auth middleware, a role editor and two organizations. Exercise the same operation from HTTP and a worker. Compare a direct policy method with a bound rule for setup, call sites and failure handling. Keep the binding only if it removes repeated work in both examples.

Test direct requests despite hidden UI controls, unknown permissions, missing route declarations, stale ownership, tenant isolation, revoked membership, canceled lookups and failed role replacements. Verify list counts and audit visibility alongside individual records. Run the persistent example with two processes and a dropped update notification before recommending it for replicated deployments.
