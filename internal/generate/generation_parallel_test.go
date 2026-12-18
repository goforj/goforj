package generate

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
)

// BenchmarkResourceGeneration measures the steady-state build path with every resource enabled.
func BenchmarkResourceGeneration(b *testing.B) {
	input := allResourceInput(b)
	selection := allResourceSelection()
	if _, err := runGenerationTasks(input, selection); err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		run, err := runGenerationTasks(input, selection)
		if err != nil || run.changedFiles != 0 {
			b.Fatalf("regenerate: %+v, %v", run, err)
		}
	}
}

// allResourceInput provides an isolated module for resource files and generated imports.
func allResourceInput(t testing.TB) generationInput {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/resources\n\ngo 1.27.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return fixtureGenerationInput(root, map[string]string{"DB_DRIVER": "sqlite", "DB_SUPPORTED_DRIVERS": "sqlite"})
}

// allResourceSelection exercises all generators, including both owners of the propagation adapter.
func allResourceSelection() GenerationSelection {
	return GenerationSelection{
		Feature:       true,
		Search:        true,
		Storage:       true,
		Cache:         true,
		Notification:  true,
		Mail:          true,
		Queue:         true,
		Events:        true,
		Database:      true,
		Observability: true,
	}
}

// TestGenerationFanOut requires all selected tasks to start even while earlier tasks are blocked.
func TestGenerationFanOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tasks := generationTasksFor(allResourceSelection())
		started := make(chan struct{}, len(tasks))
		release := make(chan struct{})
		first := errors.New("first in inventory")
		for i := range tasks {
			tasks[i].generate = func(generationInput) (int, error) {
				started <- struct{}{}
				if i == 1 {
					return 0, errors.New("first to finish")
				}
				<-release
				if i == 0 {
					return 0, first
				}
				return 1, nil
			}
		}
		tasks = append(tasks, generationTask{})
		var run generationRun
		done := make(chan error, 1)
		go func() {
			var err error
			run, err = executeGenerationTasks(generationInput{}, tasks)
			done <- err
		}()
		synctest.Wait()
		if got, want := len(started), len(tasks)-1; got != want {
			t.Errorf("started %d generators, want %d", got, want)
		}
		if len(done) != 0 {
			t.Error("returned before all generators finished")
		}
		close(release)
		if err := <-done; err != first {
			t.Fatalf("got %v, want %v", err, first)
		}
		if run.changedFiles != len(tasks)-3 || !run.dependencyFilesChanged {
			t.Errorf("missing writes from successful generators: %+v", run)
		}
	})
}

// TestConcurrentResourceGeneration checks that concurrent writers produce stable files and metadata.
func TestConcurrentResourceGeneration(t *testing.T) {
	input := allResourceInput(t)
	selection := allResourceSelection()
	first, err := runGenerationTasks(input, selection)
	if err != nil {
		t.Fatal(err)
	}
	if first.totalFiles != len(OutputPaths(selection)) || !first.dependencyFilesChanged || !first.dependencyTaskRan {
		t.Fatalf("initial run: %+v", first)
	}
	next, err := runGenerationTasks(input, selection)
	if err != nil {
		t.Fatal(err)
	}
	if next.totalFiles != first.totalFiles || next.changedFiles != 0 || next.dependencyFilesChanged || !next.dependencyTaskRan {
		t.Fatalf("second run: %+v", next)
	}
}
