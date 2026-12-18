package command

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"goforj.dev/internal/atlas/eval"
)

// TestConventionTier checks that every focused evaluation still resolves in the default suite.
func TestConventionTier(t *testing.T) {
	ids, err := eval.PromotedEvaluationIDs("core")
	if err != nil {
		t.Fatal(err)
	}
	got, err := evaluationIDsForTier(ids, "conventions")
	if err != nil || !slices.Equal(got, conventionEvaluations) || len(got) != 7 {
		t.Fatalf("conventions = %v, %v", got, err)
	}
	filtered, err := evaluationIDsForTier([]string{"add-migration", "add-job"}, "conventions")
	if err != nil || !slices.Equal(filtered, []string{"add-migration"}) {
		t.Fatalf("filtered = %v, %v", filtered, err)
	}
}

// TestPairedSummary keeps missing trials and operational errors separate from observed convention failures.
func TestPairedSummary(t *testing.T) {
	attempt := func(profile string, status eval.EndpointStatus) eval.GuidanceDiagnosticAttempt {
		return eval.GuidanceDiagnosticAttempt{Profile: profile, Result: eval.AttemptResult{
			EvaluationID: "posts", AgentOutcome: eval.AgentCompleted, EvaluationStatus: eval.EvaluationDiagnostic,
			Verification: &eval.VerificationResult{Checks: []eval.EndpointResult{
				{ID: "schema", Status: eval.EndpointPassed}, {ID: "docs", Kind: eval.RequirementQuality, Status: status, Details: "private evidence"},
				{ID: "docs", Kind: eval.RequirementQuality, Status: eval.EndpointPassed},
			}},
		}}
	}
	pair := func(a, b eval.EndpointStatus) eval.GuidanceDiagnosticResult {
		return eval.GuidanceDiagnosticResult{Attempts: []eval.GuidanceDiagnosticAttempt{attempt("agents", a), attempt("atlas", b)}}
	}
	pass, fail := eval.EndpointPassed, eval.EndpointFailed
	broken := pair(pass, pass)
	broken.Attempts[1].Error = "private evidence"
	invalid := pair(pass, pass)
	invalid.Attempts[0].Result.EvaluationStatus = eval.EvaluationEvaluatorError
	partial := pair(pass, pass)
	partial.Attempts = partial.Attempts[:1]
	skipped := pair(pass, pass)
	skipped.Attempts[1].Result.Verification.Checks = nil
	results := []eval.GuidanceDiagnosticResult{pair(pass, pass), pair(pass, fail), pair(fail, pass), pair(fail, pass), pair(fail, fail), pair(pass, eval.EndpointIneligible), broken, invalid, partial, skipped}
	var out bytes.Buffer
	printPairedSummary(&out, []string{"posts", "unstarted"}, 11, []string{"agents", "atlas"}, results)
	for _, line := range []string{"posts/quality/docs\t1\t1\t2\t1\t6", "posts/check/schema\t6\t0\t0\t0\t5", "posts/diagnostic-completed\t7\t0\t0\t0\t4", "unstarted/diagnostic-completed\t0\t0\t0\t0\t11"} {
		if !strings.Contains(out.String(), line) {
			t.Errorf("missing %q in %s", line, out.String())
		}
	}
	if strings.Contains(out.String(), "private evidence") {
		t.Fatal("summary leaked evidence")
	}
}
