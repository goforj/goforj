package workflows

// init keeps application policy changes independent of identity and schema generation.
func init() {
	registerApplicationWorkflow(applicationWorkflowDefinition{
		id: "goforj-authorization", matches: isAuthorizationTask, docsTopic: isAuthorizationTask,
		commands: []string{"{build}", "go test ./..."},
		files:    []string{".goforj.yml", "{composition}/authorization.go", "{wire}/inject_services_app.go"},
		docs:     []DocReference{{Path: "security/authorization.md", Heading: "Check Ownership"}},
		steps: []PlanStep{
			{Action: "verify the App's authorization component and identity resolver", Purpose: "use a verified account and scope"},
			{Action: "define the policy in the owning domain and check it before the service writes", Purpose: "keep HTTP, jobs and commands consistent"},
			{Action: "test a permitted edit, a different tenant and a revoked membership", Purpose: "prove denied operations leave the record unchanged"},
		},
		warnings: []string{"Use forj make:policy only when the App exposes it. Keep role assignments out of request bodies and queued grant snapshots."},
	})
}

// isAuthorizationTask separates object access checks from login and token handling.
func isAuthorizationTask(task string) bool {
	return containsAny(task, "authorization policy", "role-based access", "rbac", "ownership policy", "role permissions", "permission-protected", "authorize an action")
}
