//go:build darwin || linux

package envcontract_test

import (
	"os"
	"path/filepath"
	"testing"

	"goforj.dev/internal/envcontract"
	"golang.org/x/sys/unix"
)

// TestInitializeLeavesPrivateEnvironmentUntouched protects Vite from metadata events on Go-only rebuilds.
func TestInitializeLeavesPrivateEnvironmentUntouched(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, ".env")
	if err := os.WriteFile(path, []byte("APP_ENV=local\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// chmod changes ctime without changing the file's content or mtime.
	var before, after unix.Stat_t
	if err := unix.Stat(path, &before); err != nil {
		t.Fatal(err)
	}
	if _, err := envcontract.Initialize(root); err != nil {
		t.Fatal(err)
	}
	if err := unix.Stat(path, &after); err != nil {
		t.Fatal(err)
	}
	if before.Ctim != after.Ctim {
		t.Fatal("initializing an already private .env changed its metadata")
	}
}
