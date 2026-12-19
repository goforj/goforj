//go:build integration && verifiercalibration

package eval

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// CalibrationCommands gives each calibration phase its own copy of standard library
// build artifacts. The seed is built before any verifier runs and never receives
// writes from a candidate. Production verification always starts from empty state.
type CalibrationCommands struct {
	VerifierCommands
	StandardLibraryCache string
}

// Open preserves private module and build directories even when two phases run concurrently.
func (runner CalibrationCommands) Open(ctx context.Context, project VerifierProject) (CommandSession, error) {
	session, err := runner.VerifierCommands.Open(ctx, project)
	if err != nil || runner.StandardLibraryCache == "" {
		return session, err
	}
	cache := filepath.Join(session.(*verifierCommandSession).stateRoot, "go-cache")
	if err := os.CopyFS(cache, os.DirFS(runner.StandardLibraryCache)); err != nil {
		return nil, errors.Join(fmt.Errorf("seed calibration cache: %w", err), session.Close(ctx))
	}
	return session, nil
}
