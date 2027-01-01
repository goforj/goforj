package deploy

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"goforj.dev/internal/compose"
	"goforj.dev/internal/deploy/hoststate"
)

// TestRecoveryPolicy keeps every new failure category accountable for all
// four decisions, including mixed failures from deferred cleanup.
func TestRecoveryPolicy(t *testing.T) {
	failed := errors.New("known failure")
	for _, tc := range []struct {
		name string
		err  error
		want recoveryPolicy
	}{
		{"success", nil, recoveryPolicy{}},
		{"known failure", failed, recoveryPolicy{}},
		{"canceled before start", context.Canceled, recoveryPolicy{keepDelivery: true}},
		{"child timed out", context.DeadlineExceeded, recoveryPolicy{keepDelivery: true}},
		{"failed restoration", errors.Join(failed, errRecoveryIncomplete), recoveryPolicy{keepHandoff: true}},
		{"migration status lost", compose.ErrMigrationUnconfirmed, recoveryPolicy{unconfirmed: true, keepDelivery: true, keepHandoff: true}},
		{"activation complete", afterActivation(failed), recoveryPolicy{unconfirmed: true, keepDelivery: true, keepHandoff: true}},
		{"app receipt missing", errAppExitUnconfirmed, recoveryPolicy{lockReason: errAppExitUnconfirmed, unconfirmed: true, keepDelivery: true, keepHandoff: true}},
		{"cleanup unconfirmed", hoststate.ErrCleanupUnconfirmed, recoveryPolicy{lockReason: hoststate.ErrCleanupUnconfirmed, unconfirmed: true, keepDelivery: true, keepHandoff: true}},
		{"lost Docker response", fmt.Errorf("stop: %w", errDockerExitUnconfirmed), recoveryPolicy{lockReason: errDockerExitUnconfirmed, unconfirmed: true, keepDelivery: true, keepHandoff: true}},
		{"delivery and unlock failed", afterActivation(errors.Join(context.Canceled, errDockerExitUnconfirmed)), recoveryPolicy{lockReason: errDockerExitUnconfirmed, unconfirmed: true, keepDelivery: true, keepHandoff: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := recoveryFor(tc.err); got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

// TestRetireInterruptedImages prevents a delayed deletion racing the next
// release, while preserving best-effort cleanup for ordinary Docker failures.
func TestRetireInterruptedImages(t *testing.T) {
	h := fakeHost(t, `"image rm") exit "$IMAGE_RESULT";;`)
	for _, code := range []string{"0", "1", "255"} {
		t.Setenv("IMAGE_RESULT", code)
		err := h.retireImages(t.Context(), []string{"unused"})
		if (err != nil) != (code == "255") || errors.Is(err, errDockerExitUnconfirmed) != (code == "255") {
			t.Fatalf("image rm %s: %v", code, err)
		}
	}
}
