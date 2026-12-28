package deploy

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"goforj.dev/internal/coredeps"
)

// TestDeploymentBuildPath verifies that CI receives the pinned host tool only for the duration of the build.
func TestDeploymentBuildPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable fixture")
	}
	root := t.TempDir()
	t.Setenv("PATH", root)
	t.Setenv("TMPDIR", root)
	t.Setenv("PIN", "github.com/goforj/wire/cmd/wire@"+coredeps.MustVersionFor("github.com/goforj/wire"))
	const script = `#!/bin/sh
test "$1" = install && test "$2" = "$PIN" || exit 1
case "$MODE" in
failed) exit 1 ;;
empty) exit 0 ;;
*) echo '#!/bin/sh' >"$GOBIN/wire"; /bin/chmod 700 "$GOBIN/wire" ;;
esac`
	if err := os.WriteFile(filepath.Join(root, "go"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"failed", "empty", "install", "existing"} {
		t.Setenv("MODE", mode)
		if mode == "existing" {
			if err := os.WriteFile(filepath.Join(root, "wire"), []byte("#!/bin/sh"), 0700); err != nil {
				t.Fatal(err)
			}
		}
		path, remove, err := deploymentBuildPath(t.Context())
		if mode == "failed" || mode == "empty" {
			if err == nil {
				t.Fatal("expected installation error")
			}
		} else {
			if err != nil {
				t.Fatal(err)
			}
			if (path == root) != (mode == "existing") || os.Getenv("PATH") != root {
				t.Fatal(path)
			}
			if _, err := os.Stat(filepath.Join(filepath.SplitList(path)[0], "wire")); err != nil {
				t.Fatal(err)
			}
			remove()
		}
		if matches, err := filepath.Glob(filepath.Join(root, "forj-deploy-wire-*")); err != nil || len(matches) != 0 {
			t.Fatal(matches, err)
		}
	}
}
