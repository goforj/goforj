package eval

import (
	"reflect"
	"testing"
)

// TestEvaluateWorkflowRequiresSuccessfulTrustedGenerator proves spelling alone cannot satisfy generator conformance.
func TestEvaluateWorkflowRequiresSuccessfulTrustedGenerator(t *testing.T) {
	workflow := PromotedWorkflows()[0]
	matchingStart := Event{Kind: EventCommandStarted, Fields: map[string]string{
		EventFieldCommandID:        "command-1",
		EventFieldExecutableDigest: "sha256:forj",
		EventFieldArguments:        `["make:controller","invoices"]`,
	}}
	matchingFinish := Event{Kind: EventCommandFinished, Fields: map[string]string{
		EventFieldCommandID: "command-1",
		EventFieldExitCode:  "0",
	}}

	tests := []struct {
		name       string
		events     []Event
		digest     string
		wantStatus EndpointStatus
	}{
		{name: "matching success", events: []Event{matchingStart, matchingFinish}, digest: "sha256:forj", wantStatus: EndpointPassed},
		{name: "copied executable", events: []Event{matchingStart, matchingFinish}, digest: "sha256:other", wantStatus: EndpointFailed},
		{name: "wrong resource", events: []Event{{Kind: EventCommandStarted, Fields: map[string]string{EventFieldCommandID: "command-1", EventFieldExecutableDigest: "sha256:forj", EventFieldArguments: `["make:controller","payments"]`}}, matchingFinish}, digest: "sha256:forj", wantStatus: EndpointFailed},
		{name: "failed command", events: []Event{matchingStart, {Kind: EventCommandFinished, Fields: map[string]string{EventFieldCommandID: "command-1", EventFieldExitCode: "1"}}}, digest: "sha256:forj", wantStatus: EndpointFailed},
		{name: "missing completion", events: []Event{matchingStart}, digest: "sha256:forj", wantStatus: EndpointFailed},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result, checks := EvaluateWorkflow(workflow, test.events, test.digest, []Capability{CapabilityCommands})
			if result.Status != test.wantStatus || len(checks) != 2 || checks[0].Kind != RequirementQuality || checks[0].Status != EndpointIneligible || checks[1].Kind != RequirementWorkflow || checks[1].Status != test.wantStatus {
				t.Fatalf("EvaluateWorkflow() = %#v, %#v", result, checks)
			}
		})
	}
}

// TestEvaluateWorkflowMarksUnavailableEvidenceIneligible preserves diagnostic outcome checks without inventing conformance proof.
func TestEvaluateWorkflowMarksUnavailableEvidenceIneligible(t *testing.T) {
	result, checks := EvaluateWorkflow(PromotedWorkflows()[0], nil, "sha256:forj", nil)
	if result.Status != EndpointIneligible || len(checks) != 2 || checks[0].Status != EndpointIneligible || checks[1].Status != EndpointIneligible {
		t.Fatalf("EvaluateWorkflow() = %#v, %#v", result, checks)
	}
}

// TestEvaluateWorkflowReportsScopedInspectionWithoutMakingQualityAConformanceGate proves optional evidence stays visible and correctly ordered.
func TestEvaluateWorkflowReportsScopedInspectionWithoutMakingQualityAConformanceGate(t *testing.T) {
	workflow := WorkflowExpectation{
		ID: "workflow/v1",
		Requirements: []WorkflowRequirement{{
			ID: "inspect-service", Kind: RequirementQuality, Capability: CapabilityFileReads, Paths: []string{"internal/invoices/**"},
		}},
	}
	tests := []struct {
		name       string
		events     []Event
		wantStatus EndpointStatus
	}{
		{name: "matching read", events: []Event{{Kind: EventFileRead, Fields: map[string]string{EventFieldPath: "internal/invoices/service.go"}}}, wantStatus: EndpointPassed},
		{name: "unrelated read", events: []Event{{Kind: EventFileRead, Fields: map[string]string{EventFieldPath: "README.md"}}}, wantStatus: EndpointFailed},
		{name: "absolute Windows read", events: []Event{{Kind: EventFileRead, Fields: map[string]string{EventFieldPath: `C:\internal\invoices\service.go`}}}, wantStatus: EndpointFailed},
		{name: "read after mutation", events: []Event{{Kind: EventFileWrite, Fields: map[string]string{EventFieldPath: "internal/invoices/controller.go"}}, {Kind: EventFileRead, Fields: map[string]string{EventFieldPath: "internal/invoices/service.go"}}}, wantStatus: EndpointFailed},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result, checks := EvaluateWorkflow(workflow, test.events, "", []Capability{CapabilityFileReads})
			if result.Status != EndpointPassed || len(checks) != 1 || checks[0].Kind != RequirementQuality || checks[0].Status != test.wantStatus {
				t.Fatalf("EvaluateWorkflow() = %#v, %#v", result, checks)
			}
		})
	}
}

// TestPromotedWorkflowReturnsCopies prevents tests or callers from mutating a later evaluation's command contract.
func TestPromotedWorkflowReturnsCopies(t *testing.T) {
	first := PromotedWorkflows()
	first[0].Generators[0].Arguments[1] = "payments"
	first[0].Requirements[0].Paths[0] = "README.md"
	second := PromotedWorkflows()
	if reflect.DeepEqual(first, second) || second[0].Generators[0].Arguments[1] != "invoices" || second[0].Requirements[0].Paths[0] != "app/**" {
		t.Fatalf("promoted workflow was mutated: %#v", second)
	}
}

// TestDispatchFollowupWorkflowUsesConventionalJobPlacement keeps workflow evidence aligned with the generator's feature-owned default package.
func TestDispatchFollowupWorkflowUsesConventionalJobPlacement(t *testing.T) {
	var found *WorkflowExpectation
	for _, workflow := range PromotedWorkflows() {
		if workflow.ID == "goforj-dispatch-event-followup-job/v1" {
			found = &workflow
			break
		}
	}
	if found == nil {
		t.Fatal("dispatch follow-up workflow is absent")
	}
	want := []string{"make:job", "reports:generate"}
	if len(found.Generators) != 1 || !reflect.DeepEqual(found.Generators[0].Arguments, want) {
		t.Fatalf("dispatch generator arguments = %#v, want %#v", found.Generators, want)
	}
}

// TestAuthorizationWorkflow checks trusted generation of the requested domain policy.
func TestAuthorizationWorkflow(t *testing.T) {
	for _, workflow := range PromotedWorkflows() {
		if workflow.ID != "goforj-authorization/v1" {
			continue
		}
		for args, want := range map[string]EndpointStatus{`["make:policy","articles:edit"]`: EndpointPassed, `["make:policy","billing:edit"]`: EndpointFailed, `["make:controller","articles"]`: EndpointFailed} {
			events := []Event{{Kind: EventCommandStarted, Fields: map[string]string{EventFieldCommandID: "1", EventFieldExecutableDigest: "forj", EventFieldArguments: args}}, {Kind: EventCommandFinished, Fields: map[string]string{EventFieldCommandID: "1", EventFieldExitCode: "0"}}}
			result, _ := EvaluateWorkflow(workflow, events, "forj", []Capability{CapabilityCommands})
			if result.Status != want {
				t.Fatal(args, result)
			}
		}
		return
	}
	t.Fatal("missing authorization workflow")
}
