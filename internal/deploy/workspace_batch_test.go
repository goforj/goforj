package deploy

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"goforj.dev/internal/deploy/hoststate"
)

// TestStoreBuildsBatch deduplicates executables shared by distinct image contexts.
func TestStoreBuildsBatch(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	t.Setenv("HOSTSTATE_BATCH_CALLS", log)
	script := `#!/bin/sh
printf '%s %s\n' "$1" "$2" >> "$HOSTSTATE_BATCH_CALLS"
case "$1 $2" in
 'volume ls') printf 'forj-deploy-state-test|1|test\n';;
 'run --rm') while IFS= read -r digest; do printf '%s\n' "$digest"; done;;
 'create --pull=missing') printf '%064d\n' 1;;
 'start --attach') /bin/cat >/dev/null;;
 'rm --force') exit 0;;
 *) exit 1;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	work, err := newReleaseWork(hoststate.Store{Project: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer work.close()
	release := deploymentRelease{Project: "test", Apps: []string{"app", "worker"}, work: work, Manifest: "services:\n"}
	for i, app := range release.Apps {
		name := "image-" + strings.Repeat(string(rune('a'+i)), 64)
		path := filepath.Join(work.dir, name)
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "Dockerfile"), fmt.Appendf(nil, "FROM scratch\n# %s\n", app), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "app"), []byte("shared executable"), 0600); err != nil {
			t.Fatal(err)
		}
		release.Manifest += fmt.Sprintf("  %s:\n    build: ./%s\n", app, name)
	}
	if err := release.storeBuilds(t.Context()); err != nil {
		t.Fatal(err)
	}
	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(calls), "\n"); got != 5 {
		t.Fatalf("Docker calls=%d want=5: %s", got, calls)
	}
	if len(work.artifacts) != 2 {
		t.Fatalf("artifacts=%d", len(work.artifacts))
	}
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte("shared executable")))
	for _, a := range work.artifacts {
		if a.Binary != digest {
			t.Fatalf("unexpected digest %s", a.Binary)
		}
	}
	t.Log("two image contexts, one unique executable: Docker calls=5")
}
