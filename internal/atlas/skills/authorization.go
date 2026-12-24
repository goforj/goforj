package skills

const authorization = `
# GoForj Authorization

Inspect the selected App's components and run forj --help before choosing a maker. With authorization enabled, use forj make:policy articles:edit for a new policy in internal/articles. The stub denies until implemented. Keep business decisions in the service and bind the verified account and workspace at the caller. Never accept role assignments from the request as identity evidence.

Declare static roles in app/authorization.go. Check the actual selected version of github.com/goforj/authz before changing a persistent installation. With rbac enabled, inspect app/rbac.go and find the existing authorization migration in migrations/<app>/default. Apply it through its owning App. Keep one migration owner per shared database. For a separate role database, copy the migration into its own stream and rerender before applying it. Resolve current grants for each operation, including worker execution. Use ormrbac.New(tx) inside the same transaction as account creation. Do not publish grants from that transaction.

Configure rbac.NewCached around the ORM store in the App-owned NewRoles provider. Use the returned store for reads and edits. Every loading mode commits edits to the database before updating the cache. PerUser keeps a bounded set of active assignments in GoForj Cache. Resolve one member with roles.Lookup or roles.Grants. Use the scoped editor's Apply with the checked revision to change one or more members together. It reads assignments for the named members in batches. Read, Store.Apply and role deletion load all assignments in the scope. PerScope reads all assignments on first use. OnStartup requires migrated tables and explicit Scopes. Keep the default primary revision checks when another App, CLI, worker or replica can edit roles. Enable SingleWriter only when the same handle owns every change. Surround an application-owned transaction with Scope.ExternalWrite in that mode.

Inspect app/routes.go and app/authorization_http.go, or app/<name>/ for a named App. New controller mounts start outside RequireDeclaration. Move a protected mount to the declared group and add its full method and mounted path to the rules. In new Projects, grants.Require("articles:edit") comes from internal/http/grants. With Auth and RBAC, the sample uses the verified account ID in the "app" scope. Verify workspace membership before selecting a tenant scope. Preserve existing App-owned resolvers.

For collections, apply workspace and record visibility in the query before search, counts, pagination and exports. Use the same scope for audit history. A route permission alone does not establish ownership. For a bulk edit, check every target inside the write transaction. Roll back the entire batch if any target is hidden or the audit write fails. Test a mixed batch with an allowed item first and verify both the records and audit history.

Run forj build and forj route:list --json for an HTTP App. Check permission:articles:edit on the intended route. Test the same actor across tenants, a revoked role with an existing session and a denied write with unchanged state.
`
