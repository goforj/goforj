package atomicfile

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestWrite covers ordinary overrides and credential files that must stay private on replacement.
func TestWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings")
	for _, tc := range []struct {
		data            string
		requested, want os.FileMode
	}{
		{"first", 0640, 0640},
		{"replacement", 0644, 0640},
		{"private", 0600, 0600},
	} {
		if err := Write(path, []byte(tc.data), tc.requested); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != tc.data {
			t.Fatalf("contents = %q, error = %v", got, err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != tc.want {
			t.Fatalf("mode = %o, want %o", info.Mode().Perm(), tc.want)
		}
	}
}

// TestWriteFailure keeps a failed replacement from leaving staged data beside the destination.
func TestWriteFailure(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "existing")
	if err := os.Mkdir(existing, 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{existing, filepath.Join(dir, "missing", "settings")} {
		if err := Write(path, []byte("data"), 0600); err == nil {
			t.Fatalf("unexpected success writing %s", path)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "existing" || !entries[0].IsDir() {
		t.Fatalf("destination changed or temporary files remain: %v, %v", entries, err)
	}
}
