package devwatch

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// snapshotNameParts keeps the executable suffix intact and distinguishes owned snapshots from older anonymous copies.
func snapshotNameParts(source string) (string, string) {
	base := filepath.Base(source)
	ext := filepath.Ext(base)
	return "." + strings.TrimSuffix(base, ext) + ".run-forj-", ext
}

// createPreparedExecutable records the supervisor PID so interrupted launches can be reclaimed safely.
func createPreparedExecutable(source string) (*os.File, error) {
	prefix, ext := snapshotNameParts(source)
	return os.CreateTemp(filepath.Dir(source), prefix+strconv.Itoa(os.Getpid())+"-*"+ext)
}

// reserveShellSnapshot gives the supervisor ownership before the shell starts waiting for the build.
func reserveShellSnapshot(dir, target string) (*PreparedExecutable, error) {
	if !filepath.IsAbs(target) {
		target = filepath.Join(dir, target)
	}
	source, err := filepath.Abs(target)
	if err != nil {
		return nil, err
	}
	retireAbandonedSnapshots(source)
	// A previous first build may have started before bin existed.
	fallback := shellSnapshotFallback(source)
	retireAbandonedSnapshots(fallback)
	file, err := createPreparedExecutable(source)
	if err != nil {
		if err := os.MkdirAll(filepath.Dir(fallback), 0o700); err != nil {
			return nil, fmt.Errorf("create watcher snapshot directory: %w", err)
		}
		file, err = createPreparedExecutable(fallback)
		if err != nil {
			return nil, fmt.Errorf("reserve watcher snapshot: %w", err)
		}
	}
	snapshot := &PreparedExecutable{path: file.Name()}
	if err := file.Close(); err != nil {
		_ = snapshot.Cleanup()
		return nil, err
	}
	return snapshot, nil
}

// shellSnapshotFallback confines first-build cleanup to GoForj's own directory.
func shellSnapshotFallback(source string) string {
	base, err := os.UserCacheDir()
	if err != nil {
		base = os.TempDir()
	}
	return filepath.Join(base, "goforj", "dev-snapshots", filepath.Base(source))
}

// retireAbandonedSnapshots is best effort so an unreadable directory cannot block a valid launch.
func retireAbandonedSnapshots(source string) {
	root, err := os.OpenRoot(filepath.Dir(source))
	if err != nil {
		return
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return
	}
	prefix, ext := snapshotNameParts(source)
	for _, entry := range entries {
		name := entry.Name()
		body, ok := strings.CutPrefix(name, prefix)
		if !ok {
			continue
		}
		body, ok = strings.CutSuffix(body, ext)
		if !ok {
			continue
		}
		owner, random, ok := strings.Cut(body, "-")
		if !ok {
			continue
		}
		pid, err := strconv.ParseUint(owner, 10, 31)
		if err != nil || pid == 0 || int(pid) == os.Getpid() || strconv.FormatUint(pid, 10) != owner {
			continue
		}
		n, err := strconv.ParseUint(random, 10, 32)
		if err != nil || strconv.FormatUint(n, 10) != random {
			continue
		}
		info, err := root.Lstat(name)
		if err != nil || !info.Mode().IsRegular() || !snapshotOwnerGone(info, int(pid)) {
			continue
		}
		if current, err := root.Lstat(name); err == nil && os.SameFile(info, current) {
			_ = root.Remove(name)
		}
	}
}
