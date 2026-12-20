package workflows

import "testing"

// TestAuthorizationWorkflow keeps authentication tasks out of role administration.
func TestAuthorizationWorkflow(t *testing.T) {
	for _, task := range []string{"add an ownership policy", "implement RBAC", "configure role permissions"} {
		plan, ok := Plan(fixtureContext(), PlanRequest{Task: task})
		if !ok || plan.WorkflowID != "goforj-authorization" {
			t.Fatalf("%s: %#v", task, plan)
		}
	}
	if Classify("add a login endpoint") == "goforj-authorization" {
		t.Fatal("login classified as authorization")
	}
}
