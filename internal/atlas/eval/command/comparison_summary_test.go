package command

import (
	"bytes"
	"context"
	"errors"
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
	pair := func(a, b eval.EndpointStatus) comparisonResult {
		return comparisonResult{GuidanceDiagnosticResult: eval.GuidanceDiagnosticResult{Attempts: []eval.GuidanceDiagnosticAttempt{attempt("agents", a), attempt("atlas", b)}}}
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
	results := []comparisonResult{pair(pass, pass), pair(pass, fail), pair(fail, pass), pair(fail, pass), pair(fail, fail), pair(pass, eval.EndpointIneligible), broken, invalid, partial, skipped}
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

// TestRejectedPairRemainsUnpaired keeps individually successful attempts out of a rejected comparison.
func TestRejectedPairRemainsUnpaired(t *testing.T) {
	profiles := []string{"agents-skills", "atlas"}
	ids := []string{"add-migration"}
	results, failures := runEvaluationComparisonJobs(t.Context(), nil, evaluationComparisonJobs(ids, 1), 1, 1, func(context.Context, evaluationComparisonJob, int) (eval.GuidanceDiagnosticResult, []error) {
		pair := eval.GuidanceDiagnosticResult{LogicalTrialID: "trial"}
		for _, profile := range profiles {
			pair.Attempts = append(pair.Attempts, eval.GuidanceDiagnosticAttempt{Profile: profile, Result: eval.AttemptResult{
				EvaluationID: ids[0], AgentOutcome: eval.AgentCompleted, EvaluationStatus: eval.EvaluationDiagnostic,
				Verification: &eval.VerificationResult{Checks: []eval.EndpointResult{{ID: "migration-up", Status: eval.EndpointPassed}}},
			}})
		}
		return pair, []error{errors.New("paired treatments received different prepared trees")}
	})
	if len(failures) != 1 || len(results) != 1 || len(results[0].Attempts) != 2 {
		t.Fatal("lost diagnostic evidence")
	}
	got, err := marshalRedactedEvaluation(results[0], eval.NewRedactor(nil))
	if err != nil {
		t.Fatal(err)
	}
	want, err := marshalRedactedEvaluation(results[0].GuidanceDiagnosticResult, eval.NewRedactor(nil))
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("diagnostic JSON changed: %s, %v", got, err)
	}
	var out bytes.Buffer
	printPairedSummary(&out, ids, 1, profiles, results)
	if !strings.Contains(out.String(), "add-migration/diagnostic-completed\t0\t0\t0\t0\t1") || strings.Contains(out.String(), "migration-up\t1") {
		t.Fatal(out.String())
	}
}
