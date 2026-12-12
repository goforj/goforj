//go:build darwin

package devwatch

import (
	"os"
	"path/filepath"
	"testing"
	"time"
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
	batch := []nativeEvent{
		{Path: filepath.Join(root, "node_modules"), Flags: nativeItemIsDir},
		{Path: filepath.Join(root, "other.txt"), Flags: nativeItemCreated},
		{Path: path, Flags: nativeItemCreated},
		{Path: path, Flags: nativeItemModified},
	}
	if reconcileFileEvents(t.Context(), batch, roots, roots, descend, track, files, events) || len(events) != 1 || (<-events).op != OpCreate {
		t.Fatal("ordinary writes must emit only the new file without requesting a scan")
	}
	for _, flag := range []nativeEventFlags{nativeUserDropped, nativeKernelDropped, nativeMustScanSubDirs, nativeRootChanged, nativeItemIsDir} {
		if !reconcileFileEvents(t.Context(), []nativeEvent{{Path: root, Flags: flag}}, roots, roots, descend, track, files, events) {
			t.Errorf("flag %v requires a scan", flag)
		}
	}
}

// TestNativeCallbackOwnership protects against retaining reused system memory or blocking shutdown.
func TestNativeCallbackOwnership(t *testing.T) {
	s := nativeEventStream{id: streamIDs.Add(1), Events: make(chan []nativeEvent, 1), overflow: make(chan struct{}, 1)}
	activeStreams.Store(s.id, &s)
	defer activeStreams.Delete(s.id)
	bytes := []byte("a.go\x00")
	path := &bytes[0]
	flag := nativeEventFlags(nativeItemCreated)
	deliverNativeEvents(0, s.id, 1, &path, &flag, 0)
	bytes[0] = 'b'
	flag = nativeItemModified
	deliverNativeEvents(0, s.id, 1, &path, &flag, 0)
	deliverNativeEvents(0, s.id, 1, &path, &flag, 0)
	if len(s.overflow) != 1 {
		t.Fatal("lost events must request a rescan")
	}
	if got := (<-s.Events)[0]; got.Path != "a.go" || got.Flags != nativeItemCreated {
		t.Fatalf("borrowed native storage: %+v", got)
	}
	activeStreams.Delete(s.id)
	deliverNativeEvents(0, s.id, 1, nil, nil, 0)
}

// TestNativeSubscribeCleanup checks ownership for each failed native allocation.
func TestNativeSubscribeCleanup(t *testing.T) {
	for stage, want := range []int{0, 0, 1, 2, 3, 5} {
		t.Run(string(rune('0'+stage)), func(t *testing.T) {
			released := 0
			free := func(uintptr) { released++ }
			api := coreServices{
				stringCreate: func(uintptr, string, uint32) uintptr {
					if stage == 1 {
						return 0
					}
					return 1
				},
				arrayCreate: func(uintptr, *uintptr, int, uintptr) uintptr {
					if stage == 2 {
						return 0
					}
					return 2
				},
				create: func(uintptr, uintptr, *[5]uintptr, uintptr, uint64, float64, uint32) uintptr {
					if stage == 3 {
						return 0
					}
					return 3
				},
				queue: func(string, uintptr) uintptr {
					if stage == 4 {
						return 0
					}
					return 4
				},
				setQueue: func(uintptr, uintptr) {}, start: func(uintptr) bool { return false },
				release: free, free: free, drop: free, invalidate: free,
			}
			var s nativeEventStream
			if stage != 0 {
				s.Paths = []string{"/tmp"}
			}
			if err := s.subscribe(&api); err == nil {
				t.Fatal("expected startup failure")
			}
			if _, ok := activeStreams.Load(s.id); ok || released != want {
				t.Fatalf("registered=%v cleanup=%d, want %d", ok, released, want)
			}
		})
	}
}
