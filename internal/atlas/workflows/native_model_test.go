package workflows

import (
	"strings"
	"testing"
)

// TestNativeModelPlan uses typed models for both ordinary and explicit ORM requests.
func TestNativeModelPlan(t *testing.T) {
	req := PlanRequest{Task: "create a native ORM model for photos", App: "marketplace"}
	plan, ok := Plan(fixtureContext(), req)
	if !ok || !contains(plan.Commands, "forj marketplace make:model <table> --package <package>") || !containsPart(plan.Files, "queries_gen.go") || containsPart(plan.Files, "repository.go") || containsPart(plan.Files, "inject_repositories") {
		t.Fatalf("native plan: %+v", plan)
	}
	var steps []string
	for _, step := range plan.Steps {
		steps = append(steps, step.Action)
	}
	if !containsPart(steps, "orm.DB") || containsPart(steps, ".db-relationships.yaml") || !containsPart(ValidationPlan(fixtureContext(), req).Warnings, "rollback") {
		t.Fatalf("native steps: %v", steps)
	}
	generated := FilePolicy(FilePolicyRequest{Path: "internal/photos/queries_gen.go"})
	if generated.Editable || generated.Owner != "ormgen" {
		t.Fatalf("generated policy: %+v", generated)
	}
	model := FilePolicy(FilePolicyRequest{Task: req.Task, Path: "internal/photos/model.go", WorkflowIDs: plan.WorkflowIDs})
	if !model.Editable || !strings.Contains(model.ChangeThrough, "make:model") {
		t.Fatalf("model policy: %+v", model)
	}
	for _, task := range []string{"create a model for photos", "create a GORM model for photos"} {
		ordinary, ok := Plan(fixtureContext(), PlanRequest{Task: task})
		if !ok || !containsPart(ordinary.Files, "queries_gen.go") || containsPart(ordinary.Files, "inject_repositories") || containsPart(ordinary.Commands, "--native") {
			t.Fatalf("default model plan: %+v", ordinary)
		}
	}
}
