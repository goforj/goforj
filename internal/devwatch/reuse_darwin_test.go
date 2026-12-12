package devwatch

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// cachedExecutableFixture prepares independent launches against one managed build directory.
func cachedExecutableFixture(t *testing.T) (string, func() *PreparedExecutable) {
	t.Helper()
	source := copyDevWatchHostExecutableFixture(t)
	if err := os.Mkdir(filepath.Join(filepath.Dir(source), ".forj-build-cache"), 0o700); err != nil {
		t.Fatal(err)
	}
	prepare := func() *PreparedExecutable {
		t.Helper()
		p, err := PrepareExecutable(source)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = p.Cleanup() })
		return p
	}
	return source, prepare
}

// TestCachedExecutableOwnership ensures idle snapshots have a single owner and never substitute stale bytes.
func TestCachedExecutableOwnership(t *testing.T) {
	source, prepare := cachedExecutableFixture(t)
	cache := executableCache(source)
	stat := func(path string) os.FileInfo {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info
	}
	first := prepare()
	original := stat(first.Path())
	if err := first.Cleanup(); err != nil {
		t.Fatal(err)
	}
	second := prepare()
	if !os.SameFile(original, stat(second.Path())) || first.Path() == second.Path() {
		t.Fatal("unchanged executable was not claimed under a private launch path")
	}
	concurrent := prepare()
	if os.SameFile(original, stat(concurrent.Path())) {
		t.Fatal("concurrent launches shared an executable")
	}
	if err := concurrent.Cleanup(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(concurrent.Path()); !os.IsNotExist(err) {
		t.Fatal("concurrent launch left a private copy behind")
	}
	if !os.SameFile(original, stat(second.Path())) {
		t.Fatal("concurrent cleanup replaced an active executable")
	}
	if err := second.Cleanup(); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		warm := prepare()
		if warm.Path() != second.Path() || !os.SameFile(original, stat(warm.Path())) {
			t.Fatal("warm restart changed the verified executable or its launch path")
		}
		if err := warm.Cleanup(); err != nil {
			t.Fatal(err)
		}
	}
	expected, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"same size edit", "hard link", "symlink", "permissions"} {
		t.Run(mode, func(t *testing.T) {
			if err := os.Remove(cache); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(cache, expected, 0o700); err != nil {
				t.Fatal(err)
			}
			var err error
			switch mode {
			case "same size edit":
				changed := bytes.Clone(expected)
				changed[len(changed)-1] ^= 1
				err = os.WriteFile(cache, changed, 0o700)
			case "hard link":
				err = os.Link(cache, filepath.Join(t.TempDir(), "alias"))
			case "symlink":
				if err = os.Remove(cache); err == nil {
					err = os.Symlink(source, cache)
				}
			case "permissions":
				err = os.Chmod(cache, 0o755)
			}
			if err != nil {
				t.Fatal(err)
			}
			before := stat(cache)
			next, err := PrepareExecutable(source)
			if err != nil {
				t.Fatal(err)
			}
			defer next.Cleanup()
			actual, err := os.ReadFile(next.Path())
			if err != nil || !bytes.Equal(expected, actual) || os.SameFile(before, stat(next.Path())) {
				t.Fatalf("unsafe snapshot reused: %v", err)
			}
		})
	}
}

// TestRetireSnapshotAfterCacheReplacement protects files outside the build cache during cleanup.
func TestRetireSnapshotAfterCacheReplacement(t *testing.T) {
	source := copyDevWatchHostExecutableFixture(t)
	dir := filepath.Join(filepath.Dir(source), ".forj-build-cache")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	prepared, err := PrepareExecutable(source)
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	target := filepath.Join(outside, filepath.Base(prepared.cache))
	if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, dir); err != nil {
		t.Fatal(err)
	}
	if err := prepared.Cleanup(); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "keep" {
		t.Fatalf("destination changed: %v", err)
	}
	if _, err := os.Lstat(prepared.Path()); !os.IsNotExist(err) {
		t.Fatal("launch path was not removed")
	}
}

// TestCachedExecutableRebuild checks that editing a running App cannot change its snapshot or revive stale code.
func TestCachedExecutableRebuild(t *testing.T) {
	source, prepare := cachedExecutableFixture(t)
	if err := prepare().Cleanup(); err != nil {
		t.Fatal(err)
	}
	active := prepare()
	before, err := os.ReadFile(active.Path())
	if err != nil {
		t.Fatal(err)
	}
	changed := bytes.Clone(before)
	changed[len(changed)-1] ^= 1
	if err := os.WriteFile(source, changed, 0o755); err != nil {
		t.Fatal(err)
	}
	next := prepare()
	if data, err := os.ReadFile(next.Path()); err != nil || !bytes.Equal(data, changed) {
		t.Fatalf("rebuild launched stale code: %v", err)
	}
	if data, err := os.ReadFile(active.Path()); err != nil || !bytes.Equal(data, before) {
		t.Fatalf("rebuild changed the running copy: %v", err)
	}
	if err := active.Cleanup(); err != nil {
		t.Fatal(err)
	}
	if err := next.Cleanup(); err != nil {
		t.Fatal(err)
	}
	warm := prepare()
	if data, err := os.ReadFile(warm.Path()); err != nil || !bytes.Equal(data, changed) || warm.Path() != active.Path() {
		t.Fatalf("warm launch failed to reuse the replacement: %v", err)
	}
}

// TestCachedExecutableLockSurvivesCacheCleanup keeps the active binary exclusive when auxiliary files disappear.
func TestCachedExecutableLockSurvivesCacheCleanup(t *testing.T) {
	source, prepare := cachedExecutableFixture(t)
	if err := prepare().Cleanup(); err != nil {
		t.Fatal(err)
	}
	active := prepare()
	dir := filepath.Dir(executableCache(source))
	if err := os.Rename(dir, dir+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Restore only the binary. Ownership must follow the file across directory changes.
	if err := os.Rename(filepath.Join(dir+".old", filepath.Base(active.Path())), active.Path()); err != nil {
		t.Fatal(err)
	}
	next := prepare()
	if next.Path() == active.Path() {
		t.Fatal("cache cleanup allowed a second owner of the active binary")
	}
	if err := next.Cleanup(); err != nil {
		t.Fatal(err)
	}
	if err := active.Cleanup(); err != nil {
		t.Fatal(err)
	}
	if prepare().Path() != active.Path() {
		t.Fatal("released executable did not become reusable")
	}
}

// TestCachedExecutableMovedDirectory checks that cleanup locks the actual destination after a directory swap.
func TestCachedExecutableMovedDirectory(t *testing.T) {
	bin := t.TempDir()
	root, err := os.OpenRoot(bin)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, name := range []string{"retired", "active"} {
		if err := root.WriteFile(name, []byte(name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	lease, err := root.OpenFile("active", snapshotLockFlags, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lease.Close() })
	if err := os.Rename(bin, filepath.Join(t.TempDir(), "old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "active"), []byte("other"), 0o700); err != nil {
		t.Fatal(err)
	}
	if replaceIdleSnapshot(root, "retired", "active") {
		t.Fatal("cleanup locked the wrong directory and replaced a live executable")
	}
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	if !replaceIdleSnapshot(root, "retired", "active") {
		t.Fatal("cleanup lost the original directory after the owner exited")
	}
}
