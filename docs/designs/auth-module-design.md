# Versioned auth with a Project-owned user model

Proposed for a single Go module, `github.com/goforj/auth`. Names and fragments below illustrate the proposed API. GoForj currently renders the implementation into each Project.

A team should be able to add an organization to its user, send branded reset mail, and upgrade session handling with a change to `go.mod`. Give the Project its user model and migration history. Give the module the code that proves identity and maintains sessions. Put the choice of account mapping, mailer, providers, routes, and signup rules in ordinary App-owned Go.

## Follow one request

The App mounts the standard browser middleware on a route. The middleware validates the browser credentials and attaches a principal to the request's standard Go context. The handler asks its own repository for any domain data it needs.

```go
principal, ok := auth.FromContext(r.Context())
if !ok {
	return unauthorized(r)
}
member, err := members.ByID(r.Context(), principal.AccountID)
```

Here `unauthorized` and `members` belong to the App. The principal contains the numeric account ID and the session ID. Looking it up performs no I/O. Authentication checks account eligibility and session validity before the handler runs. Authorization belongs to the Project, which can use the member's current organization or permissions. A background job carries the identifiers its own use case requires and makes its own authorization decision.

Keep domain fields, ORM tags, credential material, and password or token methods off the principal. A Project user type needs no embedded auth model, interface methods, or type parameter. Keep the existing numeric ID for the first release because cookies, foreign keys, and API clients already depend on it. A Project may use a separate UUID as its public identifier.

## Who owns each part?

| Owner | Responsibility |
| --- | --- |
| Project | The Go user type, account table and relationships, domain repositories, roles and permissions, profile representation, and all applied migrations. The default numeric key and auth columns remain compatible with the existing schema. |
| App | The constructor selecting the account adapter, delivery implementation, and optional OAuth providers. App code selects routes, signup and operator workflows, cookie and deployment settings, bootstrap, and cleanup scheduling. |
| Auth module | Credential checks, password policy enforcement, lockout, server-side sessions and rotation, reset and verification grants, explicit identity linking, and their tests. It ships the default SQL mappings and versioned migration inputs. |
| Framework | Component selection, dependency seeding, environment-to-configuration translation, Wire assembly, starter integration, and tooling. It creates owner files once. |

For a new Project, seed the default business model under `internal/users` and the App's composition under `app/` or `app/<name>/`. Existing Projects can keep their model in its current package. The seeds are small and independently editable. Framework-owned Wire sets bind the App's selected constructor exactly once. Every subsequent render preserves the model, constructor, route choices, and existing SQL. Today's renderer already treats migrations as seeds but writes the auth implementation as framework templates. [Renderer](../../internal/forj/project_renderer.go) · [Current auth wiring](../../templates/wire/inject_auth.go.tmpl)

### The default and the first customization

The stock account adapter works against today's `users` schema. It reads explicit auth columns and performs targeted updates. Add an optional `OrganizationID` and its migration and the adapter keeps working. A login updating `last_login_at` must preserve an organization change committed concurrently. Keep the profile presenter and editor in the Project. In particular, the implementation of `/auth/me` loads the Project user and maps it to the existing public JSON fields. A custom profile field stays private until the App chooses to expose it. The profile editor delegates changes of the recovery email to the service's address-change operation. The standard route set accepts these Project handlers and keeps their existing authentication requirements. [Current account model and repository](../../templates/internal/auth/user.go.tmpl) · [Current browser controller](../../templates/internal/auth/controller.go.tmpl)

Sessions, grants, login attempts, and provider identities have different ownership. The module maintains their default storage code and invariants. The Project owns the SQL on disk. To record a device nickname, add a related table keyed by session ID. To rename the user table, bind a custom account adapter and migrate the foreign keys. An incompatible change to how refresh rotation works entails owning the corresponding code and its tests.

## Public API and dependencies

Start with one concrete service and one module version. The root package accepts Go contexts, typed inputs, and explicit dependencies. `authgorm` translates SQL results into auth outcomes and supplies the stock persistence. `authweb` translates requests, sets cookies, exposes individual handlers and a default route set, and maps errors to responses. Optional OAuth packages exchange provider credentials for a verified provider identity. These packages can import the core. The core has no dependency on HTTP handlers, GORM models or errors, environment variables, Wire, or Project packages.

This is the ordinary assembly in a generated App provider. The database accessor opens the selected connection lazily. The runtime still owns the pool and its shutdown.

```go
store := authgorm.NewStore(connections.Default, authgorm.DefaultAccounts)
service, err := auth.New(config, store, delivery)
```

A different account schema changes the second argument to a Project-owned binding such as `members.BindAccounts`. The GORM package calls that binding with the active database handle, including the transaction when an operation spans account and auth rows. A bound adapter lives only for that operation. It must use the supplied handle for every participating write. Keep GORM-specific types at this binding. The first supported storage topology puts accounts and auth records in the same database. The browser adapter accepts the service and the two Project profile handlers separately. The App still composes CSRF middleware for cookie-authenticated mutations. Site markup, redirects, and cookie handling stay in the HTTP integration.

| A developer wants to… | What they change |
| --- | --- |
| Add a domain field or relationship | Their Go model and a migration. The default adapter works as long as required fields have a value on insertion. |
| Store accounts in an existing schema | Supply an account binding. It maps credential and eligibility reads, provisioning, and targeted account mutations. The library supplies a reusable contract test suite. |
| Brand reset or verification email | Supply a delivery implementation with two operations. It receives recipient, purpose-specific grant, and expiry. Credential hashes and account storage objects stay private. |
| Add a company sign-in provider | Pass its typed implementation alongside the desired built-ins at construction. Duplicate stable provider names fail before routes are mounted. Linking uses the verified provider and subject; a matching email requires explicit linking to an authenticated account. |
| Change one browser endpoint | Mount the corresponding App handler and keep the other standard handlers. The default route helper must allow replacing a handler without repeating every route or losing endpoint-specific middleware. |
| Change password hashing or session semantics beyond the supported release | Copy the exact module tag, retain its module declaration, and use a Project-local `replace`. Record the upstream tag and port relevant fixes when updating the copy. |

The root service exposes operations such as authenticating credentials, completing a password reset, and revoking an owned session. Required collaborators are constructor arguments. Expected denials, missing records, uniqueness conflicts, and infrastructure failures have distinct typed outcomes; the browser adapter preserves existing public response behavior and avoids exposing storage errors. Cookie names, JWT claims, and SQL record types are compatibility concerns separate from the exported Go API.

Keep the account contract operation-specific. A credential lookup, an eligibility read for an authenticated session, and a targeted password replacement serve different purposes. A single `Save(User)` cannot express those guarantees. Freeze the method set only after the stock adapter and a custom `members` adapter both pass the contract tests. Further extension points need a second real use case. Roles, a universal identity-driver registry, generic ID types, and a cross-database transaction API can evolve independently if a Project needs them.

## A required domain field at signup

Consider a Project that requires an organization on every member and grants membership through single-use invitations. The invitation decides the organization. The browser cannot choose it by submitting an organization ID.

1. The App disables public account creation in the service for both local registration and first-time OAuth. Existing users can still authenticate. The Project mounts an invitation handler and owns its typed form.
2. The handler passes the form's invite proof and credentials to an explicit Project enrollment operation. The module validates the password and prepares the credential hash. Its trusted local provisioning operation invokes a Project creation function inside the same database transaction. The function captures the typed invite proof, conditionally consumes the invitation, derives the organization, and inserts the member with the required field.
3. Exactly one claim can succeed. A failed insert rolls back the claim. Trusted provisioning returns the committed account ID. The verification or login flow starts after commit.
4. An existing member may explicitly link a provider after authenticating. An App offering invitations across an OAuth redirect needs a further capability. Before shipping that combination, demonstrate how the App binds a pending enrollment to the OAuth flow on the server, carries an opaque, single-use reference across the redirect, and consumes it with the member and identity inserts. Until then, the supported invitation workflow enrolls the member first and links the provider afterward. A bare email match or an untrusted return URL supplies no membership proof.

In the proposed API, the App constructs `enrollment` with `authgorm.NewEnrollment(store, config.Passwords)`. It uses the same password policy and hashing implementation as ordinary signup. The invitation handler captures its typed form in the callback. The GORM integration supplies the transaction and the prepared account fields.

```go
create := func(ctx context.Context, tx *gorm.DB, account auth.NewAccount) (int64, error) {
	invite, err := invitations.Consume(ctx, tx, input.InviteCode)
	if err != nil {
		return 0, err
	}
	if !invite.Accepts(account.Email) {
		return 0, ErrInvitationMismatch
	}
	return members.Create(ctx, tx, invite.OrganizationID, account)
}
id, err := enrollment.CreateLocal(ctx, input.Credentials, create)
if err != nil {
	return err
}
return h.beginVerification(ctx, id)
```

Here the Project requires email verification. Its `beginVerification` calls the module's trusted verification-issuance operation for the committed account. Delivery failure can be retried for that ID without consuming the invitation a second time. An App allowing immediate login instead calls normal credential authentication after commit. The HTTP adapter issues cookies only for a successful session.

Keep this privileged operation in the App's enrollment or operator wiring. Ordinary public signup goes through the service's configured admission decision. A read-only admission policy can allow or deny entry. It never consumes invitations or calls external systems inside a transaction. This division gives a custom App a typed path for its data without a context-value convention or a general hook system.

## Guarantees at the storage boundary

| Operation | Observable outcome |
| --- | --- |
| Reset a password | Exactly one transaction can claim an unused, unexpired grant. That transaction changes the hash and revokes sessions. A failed write rolls back all three effects. A concurrent login using the previous credential cannot leave a valid session after reset. Any successful password replacement, including an operator reset, invalidates older outstanding reset grants. |
| Recover or refresh a session | Protected-request recovery preserves the current rotation semantics. Explicit refresh rotates. Independent processes using the same database cannot each commit a different successor for the same credential. Failed or stale requests must preserve a newer browser cookie. |
| Change or verify an email address | A grant can verify only the address it was issued for. An address change clears verification and invalidates pending verification and recovery grants for the previous address in the same transaction. Support this for Project writes through the account adapter as well as the default endpoint. |
| Create or link a provider identity | Account and identity creation succeed together. Concurrent callbacks cannot assign the same provider subject twice. Provider network calls occur outside database transactions. |
| Send a reset or verification message | Commit the grant before attempting delivery. A delivery error leaves a committed grant with its normal expiry. A newly accepted request supersedes the previous grant. If the App rate-limits resends, a throttled request leaves the usable grant intact. Missing, inactive, delivered, and delivery-failed accounts receive the same public reset response in normal deployments. Report infrastructure failures privately. Preserve explicit local development token exposure settings. |

The database is authoritative for account eligibility, session revocation, and single-use claims. The proposed default reads the session and account eligibility from the authoritative database before granting access. Treat a read failure as an infrastructure error and keep the handler from running. Cache public profiles or activity summaries where useful. A cache failure or a stale refill must never turn a denial into a success. Cache ownership stays inside the adapter. That also avoids requiring every Project write to call a public invalidation hook. Direct changes to a credential or verified address still need the corresponding multi-row operation. Document those entry points next to the Project's account model.

This changes the performance and freshness tradeoff of today's five-minute cached account activity check. Measure reads and latency on a protected route with two App instances, including cache failure, alongside the existing rendered benchmarks before enabling the new default. A faster design needs to demonstrate the same revocation behavior across processes. [Existing account cache](../../templates/internal/auth/user.go.tmpl) · [Existing session store](../../templates/internal/auth/session.go.tmpl) · [Existing auth flows](../../templates/internal/auth/service.go.tmpl)

## Release and adoption

**First deliverable.** Extract the session path behind the existing `internal/auth` facade in an opt-in SQLite render. Keep the existing user type, credential lookup, routes, and migration IDs. Drive the same browser through login on the old code, access on the new code, explicit refresh, and logout. A second module pin must update behavior without a rerender of auth source. This is a private implementation milestone with the stock schema and the existing hot-path behavior. Measure the new eligibility checks and roll out any hardening that changes grant validity as a separate, documented step. Publish the account API only after the custom model, invite transaction, and OAuth cases work through normal App entry points.

**Existing Projects.** Record the implementation choice in Project configuration. Absence of the new setting in an existing Project selects the legacy renderer. Pin the adopting CLI in local and CI render commands. Older CLIs may ignore the new setting and rewrite the original templates. Compare auth files to a known scaffold before offering adoption. Preserve locally edited and unknown-baseline files for explicit reconciliation. Keep their import path and `CurrentUser` behavior through a compatibility facade. Inventory exported constructors, errors, concrete repo methods, and starter consumers before claiming source compatibility. Preserve browser payloads, cookies, signing keys, password hashes, stored sessions, and eligible pending reset grants. Retain only grants whose original credential and recovery-address binding is known to be current. If the legacy data cannot establish that, explicitly expire the affected grants and request a fresh link. Report this separately from session continuity. Preserve environment defaults and failure timing for CLI invocations that never start auth. Report intentional changes independently of source compatibility.

**Schema and deployment.** Publish the supported schema and forward SQL with each release that needs a migration. Seed the original migration IDs exactly once per owning migration stream. A module update never runs SQL at startup or rewrites previously applied migrations. Use an additive migration before deploying code that requires it. Document the compatible old and new binaries, rollback order, and when old columns may be removed. A code rollback selects the old binary against the migrated database. Reverting a module pin does not reverse SQL. Run down migrations only as an independently planned data operation. If mixed writes cannot preserve an invariant, require a coordinated transition for that release. Today's verification records carry only a user ID. When introducing address-bound verification, expire and reissue pending legacy verification links whose target cannot be established. This transition is independent of session and password-reset continuity. [Existing verification grant](../../templates/internal/auth/email_verification.go.tmpl)

**Multiple Apps.** Each App selects its own database, route policy, and enabled providers. Designate one migration stream per physical auth schema and one cleanup and bootstrap owner. The first milestone supports the default App. Today's generator moves root auth SQL into the default App stream when adding named Apps. Before enabling adoption for named Apps, seed the stream for the chosen App and connection, and test both a shared database and two independent databases. Select the owner explicitly for shared storage. Apps using the same driver and account package may still use separate databases. Sharing browser login also requires deliberate agreement on signing keys, cookie scope, and session storage. Keep isolated Apps' cache namespaces separate. Document that choice in Project composition.

**Dependency and tooling checks.** Seed the module only for Projects that enable module-based auth. Use the renderer's minimum-version policy for the supported release line. Declare the compatible range explicitly during 0.x and diagnose an unsupported selection before generating bindings. An ordinary module update therefore survives the next render. Preserve explicit replacements. A fork can keep using the original import path with `replace github.com/goforj/auth => ./third_party/goforj-auth`. Verify the generation catalog, integration fixtures, and render-warm module. Wire, route listing, OpenAPI, starter UIs, CLI commands, schedules, and metrics must work through their ordinary entry points. For the standard web adapter, tie API metadata to the mounted handler and middleware. Unknown or replaced implementations must not inherit an authentication guarantee solely from a method name or import path. [Dependency sync](../../internal/forj/project_renderer.go) · [OpenAPI source recognition](../../internal/apiindex/openapi.go)

Before release, run the behavioral suite on SQLite, MySQL, and Postgres with baseline auth and optional OAuth. Include separate processes sharing a database, a custom `members` schema, duplicate or failed invitation claims, an address change during verification, a preserved branded email after update and rerender, and old/new browser fixtures. Check the largest supported multi-App render and a Project with a local module replacement. Keep most tests with the module. Keep the smaller set proving framework integration and upgrade continuity in GoForj. [Rendered integration suite](../../internal/forj/auth_integration_test.go)
