package workflows

import (
	"strings"
	"testing"
)

// TestNativeModelPlan keeps native and GORM instructions distinct for the same App.
func TestNativeModelPlan(t *testing.T) {
	req := PlanRequest{Task: "create a native ORM model for photos", App: "marketplace"}
	plan, ok := Plan(fixtureContext(), req)
	if !ok || !contains(plan.Commands, "forj marketplace make:model <table> --package <package> --native") || !containsPart(plan.Files, "queries_gen.go") || containsPart(plan.Files, "repository.go") || containsPart(plan.Files, "inject_repositories") {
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
	if !model.Editable || !strings.Contains(model.ChangeThrough, "--native") {
		t.Fatalf("model policy: %+v", model)
	}
	legacy, _ := Plan(fixtureContext(), PlanRequest{Task: "create a GORM model for photos"})
	if containsPart(legacy.Commands, "--native") || !containsPart(legacy.Files, "inject_repositories") {
		t.Fatalf("GORM plan: %+v", legacy)
	}
}
