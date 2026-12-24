package forj

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"goforj.dev/internal/devwatch"
)

// BenchmarkDevWatcherBuildGateUncontended measures the coordinator overhead around one App build phase.
func BenchmarkDevWatcherBuildGateUncontended(b *testing.B) {
	gate := newDevWatcherBuildGate()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		gate.acquire(devWatcherBuildPhaseApp)
		gate.release(devWatcherBuildPhaseApp)
	}
}

// BenchmarkDevWatcherBuildGateParallelAppPhase measures the shared read-only phase under concurrent App builds.
func BenchmarkDevWatcherBuildGateParallelAppPhase(b *testing.B) {
	gate := newDevWatcherBuildGate()
	b.ReportAllocs()
	b.RunParallel(func(parallel *testing.PB) {
		for parallel.Next() {
			gate.acquire(devWatcherBuildPhaseApp)
			gate.release(devWatcherBuildPhaseApp)
		}
	})
}

// BenchmarkDevORMGoSave measures the watcher work before an unrelated Go save skips generation.
func BenchmarkDevORMGoSave(b *testing.B) {
	dir := b.TempDir()
	for i := range 40 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("handler%d.go", i)), nil, 0600); err != nil {
			b.Fatal(err)
		}
	}
	event := devwatch.Event{Changes: []devwatch.Change{{
		Path: filepath.Join(dir, "handler0.go"), RelativePath: "internal/http/handler0.go",
	}}}
	b.ReportAllocs()
	for b.Loop() {
		if devORMOutputsOnly(event) || devORMInputsChanged(event) {
			b.Fatal("unrelated edit triggered ORM work or suppressed the build")
		}
	}
}
