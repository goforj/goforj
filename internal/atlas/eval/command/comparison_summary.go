package command

import (
	"fmt"
	"io"
	"maps"
	"slices"

	"goforj.dev/internal/atlas/eval"
)

// conventionEvaluations includes focused contracts and a complete command-to-HTTP publishing App.
var conventionEvaluations = []string{
	"add-app-command", "add-migration", "add-validated-write-endpoint", "build-posts-app",
	"create-data-resource", "model-relationships", "repair-wire-provider",
}

// comparisonResult retains both attempts for JSON output even if the supervisor rejected the pair.
type comparisonResult struct {
	eval.GuidanceDiagnosticResult
	rejected bool
}

// pairedCounts preserves direction and missing evidence even when the run stops before all jobs start.
type pairedCounts struct {
	both, controlOnly, treatmentOnly, neither int
}

// record counts a pair only when both profiles supplied a determinate result.
func (counts *pairedCounts) record(a, b eval.EndpointStatus) {
	switch {
	case a == eval.EndpointPassed && b == eval.EndpointPassed:
		counts.both++
	case a == eval.EndpointPassed && b == eval.EndpointFailed:
		counts.controlOnly++
	case a == eval.EndpointFailed && b == eval.EndpointPassed:
		counts.treatmentOnly++
	case a == eval.EndpointFailed && b == eval.EndpointFailed:
		counts.neither++
	}
}

// comparisonChecks reduces repeated check IDs within one attempt to a single outcome.
func comparisonChecks(attempt eval.GuidanceDiagnosticAttempt) map[string]eval.EndpointStatus {
	result := attempt.Result
	if attempt.Error != "" || attempt.Cause != nil || result.Verification == nil || (result.AgentOutcome != eval.AgentCompleted && result.AgentOutcome != eval.AgentAbstained) {
		return nil
	}
	switch result.EvaluationStatus {
	case eval.EvaluationDiagnostic, eval.EvaluationValid, eval.EvaluationValidAbstention:
	default:
		return nil
	}
	v := result.Verification
	checks := map[string]eval.EndpointStatus{"diagnostic-completed": eval.EndpointPassed}
	for _, check := range v.Checks {
		key := "check/" + check.ID
		if check.Kind == eval.RequirementQuality {
			key = "quality/" + check.ID
		}
		if prior, ok := checks[key]; !ok || prior == eval.EndpointPassed || check.Status == eval.EndpointFailed {
			checks[key] = check.Status
		}
	}
	return checks
}

// printPairedSummary uses planned trials as the denominator and never prints candidate-supplied evidence.
func printPairedSummary(w io.Writer, ids []string, trials int, profiles []string, results []comparisonResult) {
	if w == nil {
		return
	}
	rows := make(map[string]map[string]pairedCounts)
	for _, id := range ids {
		rows[id] = map[string]pairedCounts{"diagnostic-completed": {}}
	}
	for _, pair := range results {
		if pair.rejected || len(pair.Attempts) != 2 {
			continue
		}
		a, b := pair.Attempts[0], pair.Attempts[1]
		row := rows[a.Result.EvaluationID]
		if row == nil || a.Result.EvaluationID != b.Result.EvaluationID || a.Profile != profiles[0] || b.Profile != profiles[1] {
			continue
		}
		left, right := comparisonChecks(a), comparisonChecks(b)
		for key := range right {
			if _, ok := row[key]; !ok {
				row[key] = pairedCounts{}
			}
		}
		for key, status := range left {
			counts := row[key]
			counts.record(status, right[key])
			row[key] = counts
		}
	}
	fmt.Fprintf(w, "\nDiagnostic pairs per evaluation: %d (control=%s, treatment=%s)\n", trials, profiles[0], profiles[1])
	fmt.Fprintln(w, "evaluation/check\tboth pass\tcontrol only\ttreatment only\tboth fail\tunpaired")
	for _, id := range ids {
		for _, key := range slices.Sorted(maps.Keys(rows[id])) {
			counts := rows[id][key]
			fmt.Fprintf(w, "%s/%s\t%d\t%d\t%d\t%d\t%d\n", id, escapeEvaluationTerminalText(key), counts.both, counts.controlOnly, counts.treatmentOnly, counts.neither, trials-counts.both-counts.controlOnly-counts.treatmentOnly-counts.neither)
		}
	}
}
