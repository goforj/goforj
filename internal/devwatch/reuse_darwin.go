package devwatch

import (
	"bytes"
	"os"
	"path/filepath"
	"syscall"
)

// executableCache uses only an existing managed build directory. A fresh copy
// on macOS incurs a first-launch cost even when the linker reused its output.
func executableCache(path string) string {
	dir := filepath.Join(filepath.Dir(path), ".forj-build-cache")
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return ""
	}
	return filepath.Join(dir, filepath.Base(path)+".last-run")
}

// takeCachedExecutable keeps the verified snapshot at a stable path because
// renaming it on each launch incurs another first-launch delay on macOS.
func takeCachedExecutable(cache string, source *os.File, info os.FileInfo) *PreparedExecutable {
	if cache == "" {
		return nil
	}
	entry, err := os.Lstat(cache)
	if err != nil || entry.Mode() != 0o700 || entry.Size() != info.Size() || !privateExecutable(entry) {
		return nil
	}
	lease, err := os.OpenFile(cache, snapshotLockFlags, 0)
	if err != nil {
		return nil
	}
	if !matchesExecutable(lease, entry, source, info) || !currentSnapshot(cache, entry) {
		_ = lease.Close()
		return nil
	}
	return &PreparedExecutable{path: cache, lease: lease}
}

// snapshotLockFlags ties ownership to the executable itself. A busy snapshot must never delay a reload.
const snapshotLockFlags = os.O_RDONLY | syscall.O_EXLOCK | syscall.O_NONBLOCK | syscall.O_NOFOLLOW

// currentSnapshot rejects a cache entry replaced while its previous inode was being opened.
func currentSnapshot(path string, entry os.FileInfo) bool {
	current, err := os.Lstat(path)
	return err == nil && os.SameFile(entry, current)
}

// storeCachedExecutable moves a retired copy only when the previous snapshot is idle.
func storeCachedExecutable(path, cache string) bool {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return false
	}
	defer root.Close()
	dir := filepath.Base(filepath.Dir(cache))
	if info, err := root.Lstat(dir); err != nil || !info.IsDir() {
		return false
	}
	from, to := filepath.Base(path), filepath.Join(dir, filepath.Base(cache))
	// An atomic link fills an empty slot without overwriting a concurrent publisher.
	if err := root.Link(from, to); err == nil {
		return root.Remove(from) == nil
	} else if !os.IsExist(err) {
		return false
	}
	return replaceIdleSnapshot(root, from, to)
}

// replaceIdleSnapshot keeps the lock and rename relative to the same directory
// even if another build moves the binary directory during cleanup.
func replaceIdleSnapshot(root *os.Root, from, to string) bool {
	lease, err := root.OpenFile(to, snapshotLockFlags, 0)
	if err != nil {
		return false
	}
	defer lease.Close()
	entry, err := lease.Stat()
	if err != nil || !entry.Mode().IsRegular() {
		return false
	}
	current, err := root.Lstat(to)
	if err != nil || !os.SameFile(entry, current) {
		return false
	}
	return root.Rename(from, to) == nil
}

// privateExecutable excludes hard links and files controlled by another account.
func privateExecutable(info os.FileInfo) bool {
	stat := info.Sys().(*syscall.Stat_t)
	return stat.Nlink == 1 && stat.Uid == uint32(os.Geteuid())
}

// matchesExecutable checks actual bytes because a Go edit can preserve both size and timestamps.
func matchesExecutable(file *os.File, entry os.FileInfo, source *os.File, info os.FileInfo) bool {
	claimed, err := file.Stat()
	if err != nil || !os.SameFile(entry, claimed) || !privateExecutable(claimed) || validatePreparedExecutable(file) != nil {
		return false
	}
	var a, b [64 * 1024]byte
	for offset := int64(0); offset < info.Size(); {
		n := min(int64(len(a)), info.Size()-offset)
		_, errA := source.ReadAt(a[:n], offset)
		_, errB := file.ReadAt(b[:n], offset)
		if errA != nil || errB != nil || !bytes.Equal(a[:n], b[:n]) {
			return false
		}
		offset += n
	}
	return unchangedExecutable(source, info) && unchangedExecutable(file, entry)
}

// unchangedExecutable rejects in-place edits during verification.
func unchangedExecutable(file *os.File, before os.FileInfo) bool {
	after, err := file.Stat()
	return err == nil && after.Mode() == before.Mode() && after.Size() == before.Size() && after.ModTime().Equal(before.ModTime())
}
