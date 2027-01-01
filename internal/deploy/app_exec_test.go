package deploy

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestCustomImageReceipts distinguishes a failed capability check from a lost
// Docker session after launch, even when both return status 127.
func TestCustomImageReceipts(t *testing.T) {
	const docker = `"exec BBBB")
 test -f owner
 case "$6" in
 probe-*)
   test "$3 $4 $7" = '/bin/sh -c /dev/shm/.forj-exit-BBBB'
   case "$SCENARIO" in
   missing) exit 127 ;;
   unwritable) exit 1 ;;
   stale) printf 'previous:ready' ;;
   *) printf '%s:ready' "$6" ;;
   esac ;;
 check)
   if test "$SCENARIO" = disconnect; then exit 127; fi
   /bin/cat token ;;
 *) exit 9 ;;
 esac ;;
"exec -i")
 test -f owner
 printf '%s:0' "$7" > token
 if test "$SCENARIO" = disconnect; then exit 127; fi ;;`
	for _, scenario := range []string{"missing", "unwritable", "stale", "ready", "disconnect"} {
		t.Run(scenario, func(t *testing.T) {
			h := fakeHost(t, docker)
			t.Setenv("SCENARIO", scenario)
			r := &h.record.History.Active
			r.Binding = strings.Replace(r.Binding, "[compose.yaml]", "[compose.yaml, compose.override.yaml]", 1)
			h.record.Override = []byte("services: {}\n")
			r.Inputs = settingsDigest(h.record.Environment, h.record.Override, nil)
			writeFakeHost(t, h)
			_, _, err := Dispatch([]string{"use", "production", "--no-interaction", "migrate"}, io.Discard)
			_, lock := os.Stat("owner")
			_, launched := os.Stat("token")
			switch scenario {
			case "ready":
				if err != nil || launched != nil || !os.IsNotExist(lock) {
					t.Fatalf("valid image rejected or left locked: %v, %v, %v", err, launched, lock)
				}
			case "disconnect":
				if !errors.Is(err, errAppExitUnconfirmed) || launched != nil || lock != nil {
					t.Fatalf("unconfirmed writer lost the lock: %v, %v, %v", err, launched, lock)
				}
			default:
				if err == nil || !strings.Contains(err.Error(), "did not start") || !strings.Contains(err.Error(), "/bin/sh") ||
					!os.IsNotExist(launched) || !os.IsNotExist(lock) || errors.Is(err, errAppExitUnconfirmed) {
					t.Fatalf("expected preflight refusal before launch: %v, %v, %v", err, launched, lock)
				}
			}
		})
	}
}

// TestAppWriteScript exercises the Linux runtime's shell contract directly.
// The App alone interprets its arguments and stdin, including literal shell syntax.
func TestAppWriteScript(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the generated App image uses Linux mv -T")
	}
	t.Chdir(t.TempDir())
	const argument = "space ' \" $(touch unexpected) *\nline two"
	const app = `test "$#" -eq 2 || exit 11
read -r line || exit 12
printf '%s\n%s' "$line" "$1"
exit "$2"`
	path := filepath.Join(t.TempDir(), "receipt")
	if got, err := exec.CommandContext(t.Context(), "/bin/sh", "-c", appProbeScript, "probe", path).Output(); err != nil || string(got) != "probe:ready" {
		t.Fatalf("probe failed: %q, %v", got, err)
	}
	for _, status := range []string{"0", "42"} {
		token := "current" + status
		cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", appWriteScript, token, path, "/bin/sh", "-c", app, "app", argument, status)
		cmd.Stdin = strings.NewReader("operator input\n")
		raw, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if status == "0" && err != nil || status == "42" && (!errors.As(err, &exit) || exit.ExitCode() != 42) {
			t.Fatalf("expected status %s, got %v: %s", status, err, raw)
		}
		if string(raw) != "operator input\n"+argument {
			t.Fatalf("App input or output changed: %q", raw)
		}
		if _, err := os.Stat("unexpected"); !os.IsNotExist(err) {
			t.Fatalf("interpreted an App argument as shell code: %v", err)
		}
		raw, err = exec.CommandContext(t.Context(), "/bin/sh", "-c", appReadScript, "check", path).Output()
		if err != nil || string(raw) != token+":"+status {
			t.Fatalf("wrong invocation or exit status: %s, %v", raw, err)
		}
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("receipt permissions: %v, %v", info, err)
		}
	}
}

// TestAppWriteInterrupt simulates the terminal sending Ctrl+C to the App
// and its parent shell. The App handles the signal and finishes its own cleanup.
func TestAppWriteInterrupt(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the generated App image uses Linux mv -T")
	}
	path := filepath.Join(t.TempDir(), "receipt")
	const app = `trap 'test ! -e "$1" || exit 11; echo cleanup; exit 19' INT
kill -INT "$PPID"
kill -INT "$$"
exit 12`
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", appWriteScript, "current", path, "/bin/sh", "-c", app, "app", path)
	raw, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 19 || string(raw) != "cleanup\n" {
		t.Fatalf("lost App cleanup: %s, %v", raw, err)
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != "current:19" {
		t.Fatalf("lost interrupt status: %s, %v", raw, err)
	}
}

// TestAppReceiptWithoutSharedMemory covers a Compose override with ipc: none.
func TestAppReceiptWithoutSharedMemory(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the generated App image uses Linux mv -T")
	}
	file, err := os.CreateTemp("/tmp", ".forj-exit-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(file.Name())
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "absent", filepath.Base(file.Name()))
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", appWriteScript, "current", path, "/bin/true")
	if raw, err := cmd.CombinedOutput(); err != nil || len(raw) != 0 {
		t.Fatalf("fallback write: %v, %s", err, raw)
	}
	raw, err := exec.CommandContext(t.Context(), "/bin/sh", "-c", appReadScript, "check", path).Output()
	if err != nil || string(raw) != "current:0" {
		t.Fatalf("fallback status: %v, %s", err, raw)
	}
}

// TestAppExecStartFailure skips recovery when the local Docker client never started.
func TestAppExecStartFailure(t *testing.T) {
	run := appExecution{client: exec.CommandContext(t.Context(), filepath.Join(t.TempDir(), "missing"))}
	if err := run.write(t.Context(), nil, io.Discard); err == nil || errors.Is(err, errAppExitUnconfirmed) {
		t.Fatalf("unexpected failure before launch: %v", err)
	}
}

// TestAppExecDisconnect models a migration that outlives its Docker session.
// The absence of a session or a stale token cannot authorize the next writer.
func TestAppExecDisconnect(t *testing.T) {
	const docker = `"exec -i")
 test -f owner
 test "$3 $4 $5" = 'BBBB /bin/sh -c'
 test -n "$7"
 test "$8 $9" = '/dev/shm/.forj-exit-BBBB /app'
 printf '%s:42' "$7" > token
 exit 42 ;;
"container inspect") echo null ;;
"exec BBBB")
 test -f owner
 test "$3 $4 $6 $7" = '/bin/sh -c check /dev/shm/.forj-exit-BBBB'
 case "$SCENARIO" in
 unavailable) exit 9 ;;
 invalid) /bin/cat token; printf 'x' ;;
 stale) if test -f waiting; then /bin/cat token; else : > waiting; printf 'previous'; fi ;;
 missing) if test -f waiting; then exit 9; else : > waiting; fi ;;
 *) /bin/cat token ;;
 esac ;;`
	for _, tc := range []struct {
		scenario, want string
		inspections    int
	}{
		{"complete", "", 1},
		{"stale", "", 2},
		{"unavailable", "check App command completion", 1},
		{"invalid", "invalid App command exit status", 1},
		{"missing", "check App command completion", 2},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			fakeHost(t, docker)
			t.Setenv("SCENARIO", tc.scenario)
			_, _, err := Dispatch([]string{"use", "production", "--no-interaction", "migrate"}, io.Discard)
			var exit ExitError
			var process *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 42 || !errors.As(err, &process) || process.ExitCode() != 42 {
				t.Fatalf("lost original process status: %v", err)
			}
			calls, readErr := os.ReadFile("docker.log")
			if readErr != nil || strings.Count(string(calls), "--context fixture exec "+strings.Repeat("b", 64)) != tc.inspections {
				t.Fatalf("unexpected confirmation calls: %s, %v", calls, readErr)
			}
			_, statErr := os.Stat("owner")
			if tc.want == "" {
				if !os.IsNotExist(statErr) || errors.Is(err, errAppExitUnconfirmed) {
					t.Fatalf("completed command left a lock: %v, %v", statErr, err)
				}
			} else if statErr != nil || !errors.Is(err, errAppExitUnconfirmed) || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "forj-deploy-lock-shop-production") {
				t.Fatalf("lost lock or recovery instructions: %v, %v", statErr, err)
			}
		})
	}
}

// TestAppExitTimeout bounds recovery when the App never reports completion.
func TestAppExitTimeout(t *testing.T) {
	fakeHost(t, `"exec BBBB") printf 'previous' ;;`)
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	run := appExecution{container: strings.Repeat("b", 64), token: "current"}
	if _, err := run.waitForExit(ctx, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected the cleanup deadline, got %v", err)
	}
}

// TestAppExecDetach covers Docker returning success before the App reports
// completion, including a command which subsequently fails.
func TestAppExecDetach(t *testing.T) {
	for _, result := range []string{"0", "42", "80", "255", "unknown"} {
		t.Run(result, func(t *testing.T) {
			fakeHost(t, `"exec -i") printf '%s:%s' "$7" "$RESULT" > token ;;
"exec BBBB")
 test -f owner
 if test "$RESULT" = unknown; then exit 9; fi
 if test "$RESULT" = 42 && ! test -f detached; then : > detached; exit 0; fi
 /bin/cat token ;;`)
			t.Setenv("RESULT", result)
			_, _, err := Dispatch([]string{"use", "production", "--no-interaction", "migrate"}, io.Discard)
			_, lockErr := os.Stat("owner")
			var exit ExitError
			switch result {
			case "0":
				if err != nil || !os.IsNotExist(lockErr) {
					t.Fatalf("successful App command: %v, %v", err, lockErr)
				}
			case "unknown":
				if !errors.Is(err, errAppExitUnconfirmed) || errors.As(err, &exit) || lockErr != nil {
					t.Fatalf("unconfirmed completion released the lock or returned an App status: %v, %v", err, lockErr)
				}
			default:
				if !errors.As(err, &exit) || strconv.Itoa(exit.ExitCode()) != result || !strings.Contains(err.Error(), "status "+result) || !os.IsNotExist(lockErr) {
					t.Fatalf("detached App failure: %v, %v", err, lockErr)
				}
			}
		})
	}
}
