package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestBaseDependencies keeps optional drivers and platform C bindings out of everyday builds.
func TestBaseDependencies(t *testing.T) {
	for _, platform := range []string{"darwin", "linux", "windows"} {
		t.Run(platform, func(t *testing.T) {
			cmd := exec.Command("go", "list", "-deps", "-f", "{{.ImportPath}}", ".")
			cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+platform, "GOARCH=amd64", "GOWORK=off")
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("list CLI imports: %v\n%s", err, output)
			}
			for _, path := range strings.Fields(string(output)) {
				for _, blocked := range []string{"runtime/cgo", "github.com/aws", "github.com/testcontainers", "github.com/go-git", "github.com/fsnotify/fsevents", "modernc.org/sqlite", "github.com/go-sql-driver/mysql", "github.com/jackc/pgx", "goforj.dev/internal/backup", "goforj.dev/storage/driver/s3storage"} {
					if path == blocked || strings.HasPrefix(path, blocked+"/") {
						t.Errorf("base CLI imports %s", path)
					}
				}
			}
		})
	}
}

// BenchmarkColdInstall isolates compiled objects while reusing downloaded module sources.
func BenchmarkColdInstall(b *testing.B) {
	for b.Loop() {
		dir := b.TempDir()
		cmd := exec.Command("go", "install", ".")
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOCACHE="+filepath.Join(dir, "cache"), "GOBIN="+filepath.Join(dir, "bin"), "GOWORK=off")
		if output, err := cmd.CombinedOutput(); err != nil {
			b.Fatalf("%v\n%s", err, output)
		}
	}
}
