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

// takeCachedExecutable moves the last idle snapshot to a unique launch path.
// The linker output and concurrent processes must never share its inode.
func takeCachedExecutable(cache string, source *os.File, info os.FileInfo) *PreparedExecutable {
	if cache == "" {
		return nil
	}
	entry, err := os.Lstat(cache)
	if err != nil || entry.Mode() != 0o700 || entry.Size() != info.Size() || !privateExecutable(entry) {
		return nil
	}
	temp, err := createPreparedExecutable(source.Name())
	if err != nil {
		return nil
	}
	path := temp.Name()
	if temp.Close() != nil || !moveExecutableSnapshot(path, cache, false) {
		_ = os.Remove(path)
		return nil
	}
	if !matchesExecutable(path, entry, source, info) {
		_ = os.Remove(path)
		return nil
	}
	return &PreparedExecutable{path: path, cache: cache}
}

// privateExecutable excludes hard links and files controlled by another account.
func privateExecutable(info os.FileInfo) bool {
	stat := info.Sys().(*syscall.Stat_t)
	return stat.Nlink == 1 && stat.Uid == uint32(os.Geteuid())
}

// matchesExecutable checks actual bytes because a Go edit can preserve both size and timestamps.
func matchesExecutable(path string, entry os.FileInfo, source *os.File, info os.FileInfo) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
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
