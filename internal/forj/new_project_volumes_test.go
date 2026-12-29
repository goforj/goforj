package forj

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

// TestExistingProjectVolumes verifies discovery without a running Docker daemon.
func TestExistingProjectVolumes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell fixtures")
	}
	root := t.TempDir()
	t.Setenv("PATH", root)
	write := func(name, script string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte("#!/bin/sh\n"+script), 0755); err != nil {
			t.Fatal(err)
		}
	}
	write("docker-compose", `[ "$*" = 'config --format json' ] && [ -f ./docker-compose ] || exit 1
 echo '{"volumes":{"db":{"name":"sample_db"},"cache":{"name":"sample_cache"},"other":{"name":"sample_other"},"shared":{"name":"shared","external":true}}}'`)
	write("docker", `[ "$*" = 'volume ls --quiet' ] || exit 1
 printf '%s\n' shared sample_other2 sample_db sample_cache`)
	if got := existingProjectVolumes(root); !slices.Equal(got, []string{"sample_cache", "sample_db"}) {
		t.Fatalf("matched %v", got)
	}
	write("docker", "exit 1")
	if got := existingProjectVolumes(root); len(got) != 0 {
		t.Fatalf("unavailable daemon matched %v", got)
	}
	for _, output := range []string{"exit 1", "echo '{}'", "echo invalid"} {
		write("docker-compose", output)
		if got := existingProjectVolumes(root); len(got) != 0 {
			t.Fatalf("config %q matched %v", output, got)
		}
	}
}
