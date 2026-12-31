package deploy

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"goforj.dev/internal/compose"
)

// TestDeploymentInterrupt sends a real signal only to an isolated copy of the
// CLI operation. The parent test would otherwise risk terminating the suite.
func TestDeploymentInterrupt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	const child = "FORJ_TEST_DEPLOY_SIGNAL"
	sig := os.Getenv(child)
	if sig != "INT" && sig != "TERM" {
		for _, signal := range []string{"INT", "TERM"} {
			t.Run(signal, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDeploymentInterrupt$")
				cmd.Env = append(os.Environ(), child+"="+signal)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("interrupted CLI: %v\n%s", err, out)
				}
			})
		}
		return
	}
	h := fakeHost(t, `"exec -i")
 test -f owner
 printf '%s:0' "$7" > token
 kill -`+sig+` "$PPID"
 exec /bin/sleep 5
 ;;
"exec BBBB") test -f owner; /bin/cat token; : > confirmed ;;
"compose --project-name")
 test -f owner
 : > interrupted
 kill -`+sig+` "$PPID"
 exec /bin/sleep 5
 ;;`)
	ctx := compose.WithDockerContext(t.Context(), "fixture")
	_, err := h.runtime(ctx, h.managedCommand([]string{"stop"}, true, true), io.Discard)
	var exit ExitError
	if _, statErr := os.Stat("interrupted"); statErr != nil || !errors.As(err, &exit) || exit.ExitCode() != -1 {
		t.Fatalf("expected interruption inside the host lock: %v, %v", statErr, err)
	}
	if _, err := os.Stat("owner"); !os.IsNotExist(err) {
		t.Fatalf("interrupt stranded the deployment lock: %v", err)
	}
	if _, err := os.Stat(h.work.dir); !os.IsNotExist(err) {
		t.Fatalf("interrupt left production files on disk: %v", err)
	}
	_, err = h.runtime(ctx, h.managedCommand([]string{"migrate"}, true, true), io.Discard)
	if _, statErr := os.Stat("confirmed"); statErr != nil || !errors.As(err, &exit) || exit.ExitCode() != -1 {
		t.Fatalf("interrupt skipped confirmation on the pinned replica: %v, %v", statErr, err)
	}
	if _, err := os.Stat("owner"); !os.IsNotExist(err) {
		t.Fatalf("confirmed exit stranded the deployment lock: %v", err)
	}

	// A CI runner may terminate the parent without signaling its bundle child.
	ctx, stop := deploymentSignals(ctx)
	defer stop()
	controller := exec.CommandContext(ctx, "/bin/sh", "-c", `
trap ': > stopped; exit 1' INT
kill -`+sig+` "$PPID"
for i in 1 2 3 4 5; do /bin/sleep 0.2; done
exit 2`)
	err = runBundleController(ctx, controller, false)
	if !errors.Is(err, context.Canceled) || err != context.Cause(ctx) {
		t.Fatalf("wanted the signal cause, got %v", err)
	}
	if _, err := os.Stat("stopped"); err != nil {
		t.Fatalf("bundle controller did not stop before recovery: %v", err)
	}
}

// TestDeploymentHostLock exercises independent clients targeting the same SSH daemon.
func TestDeploymentHostLock(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	const docker = `#!/bin/sh
[ "$1 $2 $3" = "--host ssh://test volume" ] || exit 10
[ "$4" != "$FAIL" ] || exit 11
case "$4" in
create)
  if [ ! -e "$7" ]; then echo "${6#*=}" > "$7"; fi
  [ "$FAIL" != lost-create ] || exit 11
  ;;
inspect)
  if [ "$FAIL" = lost-inspect ] && [ ! -e "$7.seen" ]; then
    : > "$7.seen"
    exit 11
  fi
  read -r owner < "$7"; echo "$owner" ;;
rm) /bin/rm "$5" ;;
*) exit 12 ;;
esac`
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(docker), 0700); err != nil {
		t.Fatal(err)
	}
	args := []string{"--host", "ssh://test"}
	for _, operation := range []string{"create", "inspect"} {
		t.Run("interrupted "+operation, func(t *testing.T) {
			t.Chdir(t.TempDir())
			t.Setenv("FAIL", "lost-"+operation)
			for _, project := range []string{"new", "busy"} {
				name := "forj-deploy-lock-" + project
				if project == "busy" {
					if err := os.WriteFile(name, []byte("another-client\n"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := lockDeploymentHost(t.Context(), args, project); err == nil || !strings.Contains(err.Error(), operation) {
					t.Fatalf("accepted an unverified lock: %v", err)
				}
				body, err := os.ReadFile(name)
				if project == "new" && !os.IsNotExist(err) {
					t.Fatalf("leaked our own lock: %v", err)
				}
				if project == "busy" && (err != nil || string(body) != "another-client\n") {
					t.Fatalf("disturbed the existing owner: %v", err)
				}
			}
		})
	}
	for _, fail := range []string{"create", "inspect", "rm", "changed", "cancel"} {
		t.Run(fail, func(t *testing.T) {
			t.Setenv("FAIL", fail)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			unlock, err := lockDeploymentHost(ctx, args, fail)
			if fail == "create" || fail == "inspect" {
				if err == nil || !strings.Contains(err.Error(), fail) {
					t.Fatalf("expected %s error, got %v", fail, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := lockDeploymentHost(ctx, args, fail); err == nil || !strings.Contains(err.Error(), "held") {
				t.Fatalf("second client: %v", err)
			}
			path := "forj-deploy-lock-" + fail
			if fail == "changed" {
				if err := os.WriteFile(path, []byte("different\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			cancel()
			err = unlock()
			_, statErr := os.Stat(path)
			if fail == "cancel" {
				if err != nil || !os.IsNotExist(statErr) {
					t.Fatalf("cleanup after cancellation: %v, %v", err, statErr)
				}
			} else if err == nil || statErr != nil {
				t.Fatalf("expected retained volume: %v, %v", err, statErr)
			}
		})
	}
}
