package build

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestTemplGenerateUsesHostTarget ensures executable generation never inherits the App's deployment target.
func TestTemplGenerateUsesHostTarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Go fixture")
	}
	root := t.TempDir()
	const tool = `#!/bin/sh
test "$*" = "run github.com/a-h/templ/cmd/templ@v0.3.1118 generate" || exit 2
test "$GOOS/$GOARCH" = "$EXPECTED_HOST" || exit 3
test "$CGO_ENABLED" = 0 || exit 4
test "$PWD" = "$EXPECTED_ROOT" || exit 5
`
	if err := os.WriteFile(filepath.Join(root, "go"), []byte(tool), 0700); err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root)
	t.Setenv("EXPECTED_HOST", runtime.GOOS+"/"+runtime.GOARCH)
	t.Setenv("EXPECTED_ROOT", root)
	t.Setenv("CGO_ENABLED", "0")
	for _, target := range []struct{ os, arch string }{{"linux", "amd64"}, {"linux", "arm64"}, {"windows", "amd64"}} {
		t.Run(target.os+"/"+target.arch, func(t *testing.T) {
			t.Setenv("GOOS", target.os)
			t.Setenv("GOARCH", target.arch)
			status, err := (Pipeline{}).runTemplGenerate(root)
			if err != nil || status != "generated" {
				t.Fatalf("templ generation: %q, %v", status, err)
			}
			if os.Getenv("GOOS") != target.os || os.Getenv("GOARCH") != target.arch {
				t.Fatal("template generation changed the App's compilation target")
			}
		})
	}
}
