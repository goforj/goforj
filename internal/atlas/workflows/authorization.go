package workflows

// init keeps application policy changes independent of identity and schema generation.
func init() {
	registerApplicationWorkflow(applicationWorkflowDefinition{
		id: "goforj-authorization", matches: isAuthorizationTask, docsTopic: isAuthorizationTask,
		commands: []string{"{build}", "go test ./..."},
		files:    []string{".goforj.yml", "{composition}/authorization.go", "{wire}/inject_services_app.go"},
		docs:     []DocReference{{Path: "security/authorization.md", Heading: "Check Ownership"}, {Path: "security/authorization.md", Heading: "Declare Route Access"}, {Path: "security/authorization.md", Heading: "Cache Membership"}, {Path: "security/authorization.md", Heading: "Resolve Roles"}},
		steps: []PlanStep{
			{Action: "verify the App's authorization component and identity resolver", Purpose: "use a verified account and scope"},
			{Action: "define the policy in the owning domain and check it before the service writes", Purpose: "keep HTTP, jobs and commands consistent"},
			{Action: "for HTTP, check the RequireDeclaration mount and its full route key in authorization_http.go", Purpose: "verify the declared permission with route:list --json"},
			{Action: "for persistent roles, inspect NewRoles and identify every process that can write", Purpose: "load one member by default and keep revocations visible across Apps"},
			{Action: "for collections, filter by workspace and visibility before counting, paginating or exporting", Purpose: "keep hidden records out of totals and results"},
			{Action: "for bulk edits, check every target and commit the audit in the same transaction", Purpose: "roll back the batch when any item is denied or its audit fails"},
			{Action: "condition sensitive writes on the checked role revision and retry a failed predicate after reloading grants", Purpose: "reject a revocation committed before the business statement reads its revision"},
			{Action: "test a permitted edit, a different tenant and a revoked membership", Purpose: "prove denied operations leave the record unchanged"},
		},
		warnings: []string{"Use forj make:policy only when the App exposes it. Keep role assignments out of request bodies and queued grant snapshots."},
	})
}

// isAuthorizationTask separates object access checks from login and token handling.
func isAuthorizationTask(task string) bool {
	return containsAny(task, "authorization policy", "role-based access", "rbac", "ownership policy", "role permissions", "role caching", "authorization cache", "permission-protected", "grants.require", "route permissions", "authorize an action", "authorization for exports", "authorization for bulk edits", "permission checks for bulk edits")
}
