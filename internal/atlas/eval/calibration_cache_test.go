//go:build integration && verifiercalibration

package eval

import (
	"os"
	"path/filepath"
	"testing"
)

// TestCalibrationCacheIsolation checks that a phase cannot alter the seed or a later phase.
func TestCalibrationCacheIsolation(t *testing.T) {
	seed := t.TempDir()
	if err := os.WriteFile(filepath.Join(seed, "artifact"), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	project := VerifierProject{Root: t.TempDir()}
	runner := CalibrationCommands{
		VerifierCommands:     VerifierCommands{WorkRoot: t.TempDir(), ForjExecutable: os.Args[0]},
		StandardLibraryCache: seed,
	}
	for range 2 {
		session, err := runner.Open(t.Context(), project)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(session.(*verifierCommandSession).stateRoot, "go-cache", "artifact")
		if data, err := os.ReadFile(path); err != nil || string(data) != "original" {
			t.Fatalf("seeded artifact %q, %v", data, err)
		}
		if err := os.WriteFile(path, []byte("changed"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := session.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	runner.StandardLibraryCache = filepath.Join(seed, "missing")
	if _, err := runner.Open(t.Context(), project); err == nil {
		t.Fatal("missing seed accepted")
	}
	if entries, err := os.ReadDir(runner.WorkRoot); err != nil || len(entries) != 0 {
		t.Fatalf("leaked calibration state %v, %v", entries, err)
	}
}
