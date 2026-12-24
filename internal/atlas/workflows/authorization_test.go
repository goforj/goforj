package workflows

import "testing"

// TestAuthorizationWorkflow keeps authentication tasks out of role administration.
func TestAuthorizationWorkflow(t *testing.T) {
	for _, task := range []string{"add an ownership policy", "implement RBAC", "protect a route with grants.Require", "set route permissions", "set role permissions", "configure role permissions", "configure role caching", "configure an authorization cache", "choose and configure an authorization cache", "add authorization for exports", "add permission checks for bulk edits"} {
		plan, ok := Plan(fixtureContext(), PlanRequest{Task: task})
		if !ok || plan.WorkflowID != "goforj-authorization" {
			t.Fatalf("%s routed to %s", task, plan.WorkflowID)
		}
	}
	for _, task := range []string{"choose an authorization cache", "explain role caching"} {
		plan, ok := Plan(fixtureContext(), PlanRequest{Task: task})
		ref := DocReference{Path: "security/authorization.md", Heading: "Cache Membership"}
		if !ok || plan.WorkflowID != "goforj-read-docs" || len(plan.Commands) != 0 || !docRefsContainSection(plan.Docs, ref) {
			t.Fatalf("%s routed to %s with docs %v", task, plan.WorkflowID, plan.Docs)
		}
	}
	plan, ok := Plan(fixtureContext(), PlanRequest{Task: "explain grants.Require for route permissions"})
	ref := DocReference{Path: "security/authorization.md", Heading: "Declare Route Access"}
	if !ok || plan.WorkflowID != "goforj-read-docs" || len(plan.Commands) != 0 || !docRefsContainSection(plan.Docs, ref) {
		t.Fatalf("route question returned %s with docs %v", plan.WorkflowID, plan.Docs)
	}
	plan, ok = Plan(fixtureContext(), PlanRequest{Task: "add authorization for bulk edits"})
	ref = DocReference{Path: "security/authorization.md", Heading: "Resolve Roles"}
	if !ok || !docRefsContainSection(plan.Docs, ref) {
		t.Fatalf("bulk edit guidance is missing the visibility reference: %v", plan.Docs)
	}
	if Classify("add a login endpoint") == "goforj-authorization" {
		t.Fatal("login classified as authorization")
	}
}
