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
	if _, statErr := os.Stat("owner"); statErr != nil || !errors.Is(err, errComposeExitUnconfirmed) {
		t.Fatalf("interrupted Compose lost ownership: %v, %v", err, statErr)
	}
	if err := os.Remove("owner"); err != nil {
		t.Fatal(err)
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

// TestLostComposeClient models a daemon-side change outliving the client.
// A second operator must not enter that window, even with a fresh connection.
func TestLostComposeClient(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	for _, mode := range []string{"managed", "portable"} {
		t.Run(mode, func(t *testing.T) {
			const action = `"compose --project-name")
  test -f owner
  echo changing > daemon-operation
  exit 255;;`
			var invoke func() error
			if mode == "portable" {
				portableAppFixture(t, action)
				invoke = func() error {
					_, _, err := Dispatch([]string{"--confirm", "shop-production", "stop", "app"}, io.Discard)
					return err
				}
			} else {
				h := fakeHost(t, `"volume create") if test ! -e owner; then echo "${4#*=}" >owner; fi; exit 0;;
`+action)
				invoke = func() error {
					ctx := compose.WithDockerContext(t.Context(), "fixture")
					_, err := h.runtime(ctx, h.managedCommand([]string{"stop", "app"}, true, true), io.Discard)
					return err
				}
			}
			err := invoke()
			var exit ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 255 || !errors.Is(err, errComposeExitUnconfirmed) || !strings.Contains(err.Error(), "kept forj-deploy-lock-shop-production") {
				t.Fatalf("transport loss must preserve status and lock instructions: %v", err)
			}
			if _, err := os.Stat("daemon-operation"); err != nil {
				t.Fatal(err)
			}
			if err := invoke(); err == nil || !strings.Contains(err.Error(), "deployment lock held") {
				t.Fatalf("another writer was not blocked: %v", err)
			}
			trace, err := os.ReadFile("docker.log")
			if err != nil || strings.Count(string(trace), "compose --project-name") != 1 || strings.Contains(string(trace), "volume rm") {
				t.Fatalf("lost a lock or issued another write: %v, %s", err, trace)
			}
		})
	}
}

// TestComposeChangeExit distinguishes interrupted clients from known failures
// and a canceled request that did not even start Docker.
func TestComposeChangeExit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX exit fixture")
	}
	for _, code := range []string{"0", "1", "17", "130", "137", "143", "255"} {
		t.Run(code, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", "exit "+code)
			err := runComposeChange(t.Context(), cmd, io.Discard)
			unknown := code != "0" && code != "1" && code != "17"
			if (err == nil) != (code == "0") || errors.Is(err, errComposeExitUnconfirmed) != unknown {
				t.Fatalf("exit %s: %v", code, err)
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := runComposeChange(ctx, exec.CommandContext(ctx, "/bin/true"), io.Discard); !errors.Is(err, context.Canceled) || errors.Is(err, errComposeExitUnconfirmed) {
		t.Fatalf("pre-start cancellation left a lock: %v", err)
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
  owner="${6#*=}"
  shift 8
  if [ "$1" = --label ]; then shift 2; fi
  if [ ! -e "$1" ]; then echo "$owner" > "$1"; fi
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
				if _, err := lockDeploymentHost(t.Context(), args, project, lockDeploy); err == nil || !strings.Contains(err.Error(), operation) {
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
			unlock, err := lockDeploymentHost(ctx, args, fail, lockDeploy)
			if fail == "create" || fail == "inspect" {
				if err == nil || !strings.Contains(err.Error(), fail) {
					t.Fatalf("expected %s error, got %v", fail, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := lockDeploymentHost(ctx, args, fail, lockDeploy); err == nil || !strings.Contains(err.Error(), "held") {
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

// TestDeploymentLockDiagnostics preserves foreign locks while showing only safe metadata.
func TestDeploymentLockDiagnostics(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	for _, test := range []struct{ name, metadata, operation, created string }{
		{"current", "|rollback|2026-12-30T14:12:15Z", "rollback", "2026-12-30T14:12:15Z"},
		{"legacy", "|<no value>|2026-12-30T14:12:15Z", "unknown", "2026-12-30T14:12:15Z"},
		{"legacy response", "", "unknown", "unknown"},
		{"run", "|deploy|2026-12-30T14:12:15Z|242", "deploy", "2026-12-30T14:12:15Z"},
		{"invalid run", "|deploy|2026-12-30T14:12:15Z|SECRET_RUN", "deploy", "2026-12-30T14:12:15Z"},
		{"untrusted", "|SECRET_ARGUMENT|SECRET_TIMESTAMP", "unknown", "unknown"},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			t.Setenv("PATH", dir)
			t.Setenv("LOCK_TEST_METADATA", test.metadata)
			t.Setenv("GITHUB_ACTIONS", "false")
			t.Setenv("GITHUB_RUN_ID", "242")
			script := `#!/bin/sh
set -eu
printf '%s\n' "$1 $2" >> calls
case "$1 $2" in
 'volume create')
  test "$3" = --label
  case "$4" in dev.goforj.deploy.owner=*) ;; *) exit 1;; esac
  test "$5" = --label
  test "$6" = dev.goforj.deploy.operation=deploy
  test "$7" = forj-deploy-lock-shop
  ;;
 'volume inspect') printf 'foreign-owner%s\n' "$LOCK_TEST_METADATA" ;;
 *) exit 1 ;;
esac
`
			if err := os.WriteFile("docker", []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			_, err := lockDeploymentHost(t.Context(), nil, "shop", lockDeploy)
			if err == nil {
				t.Fatal("accepted foreign lock")
			}
			for _, want := range []string{"operation: " + test.operation, "created: " + test.created, "docker volume inspect forj-deploy-lock-shop", "owning operation has stopped", "docker volume rm forj-deploy-lock-shop", "lock age alone"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("missing %q in %v", want, err)
				}
			}
			if strings.Contains(err.Error(), "GitHub Actions run 242") != (test.name == "run") {
				t.Errorf("wrong owner hint: %v", err)
			}
			if strings.Contains(err.Error(), "SECRET") || strings.Contains(err.Error(), "foreign-owner") {
				t.Fatalf("exposed arbitrary lock metadata: %v", err)
			}
			calls, readErr := os.ReadFile("calls")
			if readErr != nil || string(calls) != "volume create\nvolume inspect\n" {
				t.Fatalf("foreign lock caused extra calls or removal: %s, %v", calls, readErr)
			}
		})
	}
}

// TestLockOperationNames prevents arbitrary caller input from becoming Docker metadata.
func TestLockOperationNames(t *testing.T) {
	for _, operation := range []lockOperation{lockDeploy, lockRollback, lockUnroute, lockRuntime, lockBundle} {
		if got := operation.safeName(); got != string(operation) {
			t.Errorf("operation %q became %q", operation, got)
		}
	}
	for _, operation := range []lockOperation{"", "--secret=private", "a\nb"} {
		if got := operation.safeName(); got != "unknown" {
			t.Errorf("unsafe operation became %q", got)
		}
	}
}

// TestGitHubRunID rejects absent, zero, out-of-range or nonnumeric job identifiers.
func TestGitHubRunID(t *testing.T) {
	for _, value := range []string{"", "0", "-7", "+5", "18446744073709551616", "1\nextra", "1|3", "arbitrary"} {
		if got := githubRunID(value); got != "" {
			t.Errorf("accepted run identifier %q", value)
		}
	}
	if got := githubRunID("12345678901"); got != "12345678901" {
		t.Errorf("unexpected run identifier %q", got)
	}
}

// TestDeploymentLockMetadata keeps acquisition and release at two Docker calls each.
func TestDeploymentLockMetadata(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("GITHUB_RUN_ID", "12345678901")
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	script := `#!/bin/sh
set -eu
printf '%s\n' "$1 $2" >> calls
case "$1 $2" in
 'volume create')
  test "$7" = --label && test "$8" = dev.goforj.deploy.github-run=12345678901 || exit 1
  test "$9" = forj-deploy-lock-shop
  printf '%s|%s|2026-12-30T14:12:15Z\n' "${4#*=}" "${6#*=}" > owner ;;
 'volume inspect') /bin/cat owner ;;
 'volume rm') /bin/rm owner ;;
 *) exit 1 ;;
esac
`
	if err := os.WriteFile("docker", []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	unlock, err := lockDeploymentHost(t.Context(), nil, "shop", lockRollback)
	if err != nil {
		t.Fatal(err)
	}
	metadata, err := os.ReadFile("owner")
	if err != nil || !strings.HasSuffix(string(metadata), "|rollback|2026-12-30T14:12:15Z\n") {
		t.Fatalf("missing operation metadata: %s, %v", metadata, err)
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("owner"); !os.IsNotExist(err) {
		t.Fatalf("retained owned lock: %v", err)
	}
	calls, err := os.ReadFile("calls")
	if err != nil || string(calls) != "volume create\nvolume inspect\nvolume inspect\nvolume rm\n" {
		t.Fatalf("unexpected happy-path round trips: %s, %v", calls, err)
	}
}
