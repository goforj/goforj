package deploy

import (
	"context"
	"errors"

	"goforj.dev/internal/compose"
	"goforj.dev/internal/deploy/hoststate"
)

// errDockerExitUnconfirmed distinguishes a lost Docker client from a definite write failure.
var errDockerExitUnconfirmed = errors.New("Docker disconnected before confirming the change")

// errAppExitUnconfirmed protects a command whose receipt could not be verified.
var errAppExitUnconfirmed = errors.New("an App command may still be running")

// errDeploymentResultUnconfirmed prevents replay after activation if bookkeeping failed.
var errDeploymentResultUnconfirmed = errors.New("deployment may have completed. Verify its result before retrying")

// errRecoveryIncomplete preserves the candidate when automatic restoration failed.
var errRecoveryIncomplete = errors.New("last healthy release recovery is incomplete")

// recoveryPolicy separates the host's write lock from delivery deduplication
// and the candidate serving traffic while the operator reconciles a release.
type recoveryPolicy struct {
	lockReason   error
	unconfirmed  bool
	keepDelivery bool
	keepHandoff  bool
}

// recoveryFor is the single decision point for compensation, cleanup and
// redelivery. A started migration already has a live service guard. Losing
// its exit status prevents replay without requiring manual lock removal.
func recoveryFor(err error) recoveryPolicy {
	if err == nil {
		return recoveryPolicy{}
	}
	var policy recoveryPolicy
	for _, cause := range []error{errDockerExitUnconfirmed, errAppExitUnconfirmed, hoststate.ErrCleanupUnconfirmed} {
		if errors.Is(err, cause) {
			policy.lockReason = cause
			break
		}
	}
	policy.unconfirmed = policy.lockReason != nil || errors.Is(err, compose.ErrMigrationUnconfirmed) || errors.Is(err, errDeploymentResultUnconfirmed)
	policy.keepDelivery = policy.unconfirmed || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
	policy.keepHandoff = policy.unconfirmed || errors.Is(err, errRecoveryIncomplete)
	return policy
}

// afterActivation keeps a completed migration out of the retry queue when
// publishing the route, saving host history or reporting the result failed.
func afterActivation(err error) error {
	if err == nil || errors.Is(err, errDeploymentResultUnconfirmed) {
		return err
	}
	return errors.Join(errDeploymentResultUnconfirmed, err)
}
