package devwatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
)

// TestInterruptedPreparation leaves a snapshot behind exactly as a killed watcher would.
func TestInterruptedPreparation(t *testing.T) {
	if path := os.Getenv("FORJ_TEST_INTERRUPTED_SOURCE"); path != "" {
		p, err := PrepareExecutable(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path+".path", []byte(p.Path()), 0600); err != nil {
			t.Fatal(err)
		}
		os.Exit(42)
	}
	source := copyDevWatchHostExecutableFixture(t)
	child := exec.Command(os.Args[0], "-test.run=^TestInterruptedPreparation$")
	child.Env = append(os.Environ(), "FORJ_TEST_INTERRUPTED_SOURCE="+source)
	if err := child.Run(); err == nil || child.ProcessState == nil || child.ProcessState.ExitCode() != 42 {
		t.Fatalf("child exit: %v", err)
	}
	data, err := os.ReadFile(source + ".path")
	if err != nil {
		t.Fatal(err)
	}
	path := string(data)
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(source)
	dead := ".app.run-forj-" + strconv.Itoa(child.Process.Pid) + "-"
	keep := []string{
		".app.run-12345", "app.run.abcdef",
		dead + "1.bak", dead + "01", dead + "4294967296", dead + "123.exe",
		".other.run-forj-" + strconv.Itoa(child.Process.Pid) + "-123",
		".app.run-forj-" + strconv.Itoa(os.Getpid()) + "-456",
		".app.run-forj-" + strconv.Itoa(os.Getppid()) + "-789",
	}
	for _, name := range keep {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, dead+"2"), 0700); err != nil {
		t.Fatal(err)
	}
	keep = append(keep, dead+"2")
	if runtime.GOOS != "windows" {
		if err := os.Symlink(source, filepath.Join(dir, dead+"3")); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(filepath.Join(dir, keep[0]), filepath.Join(dir, dead+"4")); err != nil {
			t.Fatal(err)
		}
		keep = append(keep, dead+"3", dead+"4")
	}
	next, err := PrepareExecutable(source)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Cleanup()
	for _, name := range keep {
		if _, err := os.Lstat(filepath.Join(dir, name)); err != nil {
			t.Errorf("expected %q to survive: %v", name, err)
		}
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("orphan %s still exists: %v", filepath.Base(path), err)
	}
}

// TestShellSnapshotFailedStart checks ownership transfer even when no child can be reaped.
func TestShellSnapshotFailedStart(t *testing.T) {
	isolateSnapshotCache(t)
	dir := t.TempDir()
	cleaned := false
	_, err := startManagedProcess("missing", Command{
		Args:           []string{filepath.Join(dir, "missing")},
		Dir:            dir,
		SnapshotTarget: "app",
		cleanup: func() error {
			cleaned = true
			return nil
		},
	})
	if err == nil || !cleaned {
		t.Fatalf("start error %v, cleaned %t", err, cleaned)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("leftover snapshots: %v, %v", entries, err)
	}
}

// TestShellSnapshotBeforeFirstBuild checks the temporary fallback for a missing output directory.
func TestShellSnapshotBeforeFirstBuild(t *testing.T) {
	isolateSnapshotCache(t)
	dir := t.TempDir()
	snapshot, err := reserveShellSnapshot(dir, "bin/app")
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Cleanup()
	if _, err := os.Stat(snapshot.Path()); err != nil {
		t.Fatal(err)
	}
	if err := snapshot.Cleanup(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(snapshot.Path()); !os.IsNotExist(err) {
		t.Fatalf("snapshot remains: %v", err)
	}
}

// isolateSnapshotCache prevents cleanup tests from scanning a developer's cache.
func isolateSnapshotCache(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	for _, key := range []string{"HOME", "LOCALAPPDATA", "XDG_CACHE_HOME", "TMPDIR"} {
		t.Setenv(key, dir)
	}
}

// TestInterruptedFirstBuild recovers a fallback copy even when bin exists on the next start.
func TestInterruptedFirstBuild(t *testing.T) {
	if dir := os.Getenv("FORJ_TEST_FIRST_BUILD"); dir != "" {
		if _, err := reserveShellSnapshot(dir, "bin/app"); err != nil {
			t.Fatal(err)
		}
		os.Exit(42)
	}
	isolateSnapshotCache(t)
	dir := t.TempDir()
	child := exec.Command(os.Args[0], "-test.run=^TestInterruptedFirstBuild$")
	child.Env = append(os.Environ(), "FORJ_TEST_FIRST_BUILD="+dir)
	if err := child.Run(); err == nil || child.ProcessState == nil || child.ProcessState.ExitCode() != 42 {
		t.Fatalf("first build: %v", err)
	}
	fallback := filepath.Dir(shellSnapshotFallback("app"))
	entries, err := os.ReadDir(fallback)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected one abandoned copy: %v, %v", entries, err)
	}
	if err := os.Mkdir(filepath.Join(dir, "bin"), 0700); err != nil {
		t.Fatal(err)
	}
	next, err := reserveShellSnapshot(dir, "bin/app")
	if err != nil {
		t.Fatal(err)
	}
	defer next.Cleanup()
	if filepath.Dir(next.Path()) != filepath.Join(dir, "bin") {
		t.Fatalf("unexpected path %s", next.Path())
	}
	entries, err = os.ReadDir(fallback)
	if err != nil || len(entries) != 0 {
		t.Fatalf("leftover copies: %v, %v", entries, err)
	}
}

// TestShellSnapshotUnavailable checks that a reservation failure still releases prior resources.
func TestShellSnapshotUnavailable(t *testing.T) {
	isolateSnapshotCache(t)
	dir := t.TempDir()
	fallback := filepath.Dir(shellSnapshotFallback("app"))
	if err := os.MkdirAll(filepath.Dir(fallback), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fallback, nil, 0600); err != nil {
		t.Fatal(err)
	}
	cleaned := false
	_, err := startManagedProcess("blocked", Command{
		Args: []string{"unreachable"},
		Dir:  dir, SnapshotTarget: "missing/app",
		cleanup: func() error { cleaned = true; return nil },
	})
	if err == nil || !cleaned {
		t.Fatalf("start error %v, cleaned %t", err, cleaned)
	}
}
