package devwatch

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// TestCachedExecutableOwnership ensures idle snapshots have a single owner and never substitute stale bytes.
func TestCachedExecutableOwnership(t *testing.T) {
	source := copyDevWatchHostExecutableFixture(t)
	if err := os.Mkdir(filepath.Join(filepath.Dir(source), ".forj-build-cache"), 0o700); err != nil {
		t.Fatal(err)
	}
	cache := executableCache(source)
	prepare := func() *PreparedExecutable {
		t.Helper()
		p, err := PrepareExecutable(source)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = p.Cleanup() })
		return p
	}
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
	if err := second.Cleanup(); err != nil {
		t.Fatal(err)
	}
	expected, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"same size edit", "hard link", "symlink", "permissions"} {
		t.Run(mode, func(t *testing.T) {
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
