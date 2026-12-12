//go:build darwin && cgo

package devwatch

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fsnotify/fsevents"
)

// TestFSEventsRootRecovery verifies that a replaced tree keeps receiving notifications.
func TestFSEventsRootRecovery(t *testing.T) {
	testDevWatchRootRecovery(t, BackendAuto)
}

// TestFSEventsEditorSave exercises canonical paths, atomic editor saves and deletes without polling.
func TestFSEventsEditorSave(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "controller.go")
	if err := os.WriteFile(path, []byte("package a"), 0600); err != nil {
		t.Fatal(err)
	}
	engine, err := NewEngine(EngineConfig{Watchers: []Spec{{
		Name:             "app",
		Roots:            []string{root},
		Includes:         []Matcher{mustDevWatchMatcher(t, ".go")},
		UseBuildDebounce: true,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	if engine.Health().Backend != BackendNotify {
		t.Fatalf("unexpected fallback: %+v", engine.Health())
	}
	tmp := filepath.Join(root, ".save")
	if err := os.WriteFile(tmp, []byte("package b"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
	if change := awaitDevWatchChange(t, engine.Events(), path, 3*time.Second); change.Op&OpWrite == 0 {
		t.Fatalf("expected write: %v", change)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if change := awaitDevWatchChange(t, engine.Events(), path, 3*time.Second); change.Op&OpRemove == 0 {
		t.Fatalf("expected removal: %v", change)
	}
}

// TestFSEventsRescan keeps ignored subtrees cheap and handles incomplete native batches.
func TestFSEventsRescan(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "changed.go")
	if err := os.WriteFile(path, []byte("package app"), 0600); err != nil {
		t.Fatal(err)
	}
	roots := []string{root}
	track := func(path string) bool { return filepath.Ext(path) == ".go" }
	descend := func(path string) bool { return filepath.Base(path) != "node_modules" }
	files := make(map[string]devWatchFileFingerprint)
	events := make(chan devWatchRawEvent, 4)
	batch := []fsevents.Event{
		{Path: filepath.Join(root, "node_modules"), Flags: fsevents.ItemIsDir},
		{Path: filepath.Join(root, "other.txt"), Flags: fsevents.ItemCreated},
		{Path: path, Flags: fsevents.ItemCreated},
		{Path: path, Flags: fsevents.ItemModified},
	}
	if reconcileFileEvents(t.Context(), batch, roots, roots, descend, track, files, events) || len(events) != 1 || (<-events).op != OpCreate {
		t.Fatal("ordinary writes must emit only the new file without requesting a scan")
	}
	for _, flag := range []fsevents.EventFlags{fsevents.UserDropped, fsevents.KernelDropped, fsevents.MustScanSubDirs, fsevents.RootChanged, fsevents.ItemIsDir} {
		if !reconcileFileEvents(t.Context(), []fsevents.Event{{Path: root, Flags: flag}}, roots, roots, descend, track, files, events) {
			t.Errorf("flag %v requires a scan", flag)
		}
	}
}
