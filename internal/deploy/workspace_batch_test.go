package deploy

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"goforj.dev/internal/deploy/hoststate"
)

// TestStoreBuildsBatch deduplicates executables shared by distinct image contexts.
func TestStoreBuildsBatch(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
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
	release := deploymentRelease{Project: "test", Apps: []string{"app", "worker"}, releaseContext: releaseContext{work: work}, Manifest: "services:\n"}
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
	before := work.artifacts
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
	if len(before) != 0 {
		t.Fatal("upload changed the saved artifact index before staging")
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

// TestFetchBuildsBatch recovers shared binaries once while verifying each image context.
func TestFetchBuildsBatch(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	for _, failure := range []string{"", "checksum", "helper", "missing artifact", "image mismatch"} {
		t.Run(failure, func(t *testing.T) {
			dir := t.TempDir()
			log := filepath.Join(dir, "calls")
			request := filepath.Join(dir, "request")
			response := filepath.Join(dir, "response")
			t.Setenv("HOSTSTATE_FETCH_CALLS", log)
			t.Setenv("HOSTSTATE_FETCH_REQUEST", request)
			t.Setenv("HOSTSTATE_FETCH_RESPONSE", response)
			t.Setenv("HOSTSTATE_FETCH_FAILURE", failure)
			script := `#!/bin/sh
printf '%s %s\n' "$1" "$2" >> "$HOSTSTATE_FETCH_CALLS"
case "$1 $2" in
 'volume ls') printf 'forj-deploy-state-test|1|test\n';;
 'run --rm') /bin/cat > "$HOSTSTATE_FETCH_REQUEST"
  /bin/cat "$HOSTSTATE_FETCH_RESPONSE"
  [ "$HOSTSTATE_FETCH_FAILURE" != helper ];;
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
			binary := []byte("shared executable\x00\n")
			digest := fmt.Sprintf("%x", sha256.Sum256(binary))
			release := deploymentRelease{Project: "test", Apps: []string{"app", "worker"}, releaseContext: releaseContext{work: work}, Manifest: "services:\n"}
			for _, app := range release.Apps {
				recipe := fmt.Sprintf("FROM scratch\n# %s\n", app)
				name := fmt.Sprintf("image-%x", sha256.Sum256(append([]byte(recipe), binary...)))
				release.Manifest += fmt.Sprintf("  %s:\n    build: ./%s\n", app, name)
				if failure == "image mismatch" {
					recipe += "# altered\n"
				}
				if failure != "missing artifact" {
					work.artifacts[name] = artifact{Binary: digest, Dockerfile: recipe}
				}
			}
			payload := binary
			if failure == "checksum" {
				payload = []byte("corrupt")
			}
			stream := fmt.Appendf(nil, "%s %d\n", digest, len(payload))
			if err := os.WriteFile(response, append(stream, payload...), 0600); err != nil {
				t.Fatal(err)
			}
			err = release.fetchBuilds(t.Context())
			if failure != "" {
				if err == nil {
					t.Fatal("recovered invalid build")
				}
				if (failure == "checksum" || failure == "helper") && !strings.Contains(err.Error(), "from deployment host") {
					t.Fatal("lost recovery error context", err)
				}
				return
			}
			calls, err := os.ReadFile(log)
			if err != nil || strings.Count(string(calls), "\n") != 2 {
				t.Fatal("expected two Docker calls for both build contexts", string(calls), err)
			}
			input, err := os.ReadFile(request)
			if err != nil || string(input) != digest+"\n" {
				t.Fatal("shared binary transferred more than once", string(input), err)
			}
			for name := range work.artifacts {
				got, _, err := deploymentImageName(filepath.Join(work.dir, name), "")
				if err != nil || got != name {
					t.Fatal("recovered image failed verification", err)
				}
			}
			if err := os.Remove(filepath.Join(dir, "docker")); err != nil {
				t.Fatal(err)
			}
			if err := release.fetchBuilds(t.Context()); err != nil {
				t.Fatal("already recovered contexts used Docker", err)
			}
			t.Log("two image contexts, one unique executable: Docker calls=2")
		})
	}
}
