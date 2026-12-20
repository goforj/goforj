package skills

const authorization = `
# GoForj Authorization

Inspect the selected App's components and run forj --help before choosing a maker. With authorization enabled, use forj make:policy articles:edit for a new policy in internal/articles. The stub denies until implemented. Keep business decisions in the service and bind the verified account and workspace at the caller. Never accept role assignments from the request as identity evidence.

Declare static roles in app/authorization.go. Check the actual selected version of github.com/goforj/authz before changing a persistent installation. With rbac enabled, inspect app/rbac.go and find the existing authorization migration in migrations/<app>/default. Apply it through its owning App. Keep one migration owner per shared database. For a separate role database, copy the migration into its own stream and rerender before applying it. Resolve current grants for each operation, including worker execution. Use ormrbac.New(tx) inside the same transaction as account creation. Do not publish grants from that transaction.

Keep controller mounts visible in app/routes.go. For a generated authorization App, edit app/authorization_http.go to classify protected routes and resolve membership. Use the corresponding app/<name>/ files in additional Apps. Run forj build and forj route:list --json for an HTTP App. Test the same actor across tenants, a revoked role with an existing session, and a denied write with unchanged state.
`
