package deploy

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"goforj.dev/internal/compose"
)

// portableAppFixture serves a generated bundle without managed host state.
func portableAppFixture(t *testing.T, extra string) {
	t.Helper()
	h := fakeHost(t, `"volume create") if test ! -e owner; then echo "${4#*=}" >owner; fi; exit 0;;
"volume ls")
 case "$PORTABLE_STATE" in
 present) echo 'forj-deploy-state-shop-production|1|shop-production';;
 foreign) echo 'forj-deploy-state-shop-production|1|other';;
 error) exit 9;;
 esac
 exit 0;;
`+extra)
	for path, body := range map[string]string{
		"forj.deploy.yml": h.record.History.Active.Binding + "migrations: [migrate_app]\n",
		"compose.yaml":    h.record.History.Active.Manifest + "  migrate_app:\n    image: scratch\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PORTABLE_STATE", "")
}

// TestPortableAppWriteGuards blocks mutations before App execution when ownership is uncertain.
func TestPortableAppWriteGuards(t *testing.T) {
	for _, tc := range []struct{ name, extra, want string }{
		{"held lock", "", "deployment lock held"},
		{"managed state", "", "has managed deployment state"},
		{"foreign state", "", "deployment state volume ownership mismatch"},
		{"state inspection failure", "", "check managed deployment state"},
		{"running migration", `"ps -a") echo '{"project":"shop-production","id":"BBBB","service":"migrate_app","state":"running"}' ;;`, "migration migrate_app is still running"},
		{"paused migration", `"ps -a") echo '{"project":"shop-production","id":"BBBB","service":"migrate_app","state":"paused"}' ;;`, "migration migrate_app is still paused"},
		{"restarting migration", `"ps -a") echo '{"project":"shop-production","id":"BBBB","service":"migrate_app","state":"restarting"}' ;;`, "migration migrate_app is still restarting"},
		{"different release", `"ps -a") echo '{"project":"shop-production","id":"BBBB","service":"app","state":"running","build":"different"}' ;;`, "differs from this deployment"},
		{"service inspection failure", `"ps -a") exit 9 ;;`, "exit status 9"},
		{"no running App", `"ps -a") ;;`, "no running container"},
		{"missing manifest", "", "compose.yaml"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			portableAppFixture(t, tc.extra)
			switch tc.name {
			case "held lock":
				if err := os.WriteFile("owner", []byte("other-operator"), 0600); err != nil {
					t.Fatal(err)
				}
			case "managed state":
				t.Setenv("PORTABLE_STATE", "present")
			case "foreign state":
				t.Setenv("PORTABLE_STATE", "foreign")
			case "state inspection failure":
				t.Setenv("PORTABLE_STATE", "error")
			case "missing manifest":
				if err := os.Remove("compose.yaml"); err != nil {
					t.Fatal(err)
				}
			}
			cmd, handled, err := Dispatch([]string{"migrate"}, io.Discard)
			if !handled || cmd != nil || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("guard failed: %v, %v, %v", cmd, handled, err)
			}
			calls, err := os.ReadFile("docker.log")
			if err != nil || strings.Contains(string(calls), " exec ") {
				t.Fatalf("App executed before validation: %s, %v", calls, err)
			}
			owner, lockErr := os.ReadFile("owner")
			if tc.name == "held lock" {
				if lockErr != nil || string(owner) != "other-operator" {
					t.Fatalf("foreign lock changed: %s, %v", owner, lockErr)
				}
			} else if !os.IsNotExist(lockErr) {
				t.Fatalf("guard left its own lock: %v", lockErr)
			}
		})
	}
}

// TestPortableAppWriteCompletion applies receipt checks to every mutating App invocation.
func TestPortableAppWriteCompletion(t *testing.T) {
	for _, command := range [][]string{{"migrate"}, {"custom:write", "--dry-run"}, {"custom:write", "--help"}, {"--", "app", "custom:write"}} {
		for _, result := range []string{"0", "42", "unknown", "disconnect"} {
			t.Run(strings.Join(command, " ")+"/"+result, func(t *testing.T) {
				portableAppFixture(t, `"exec -i")
 test -f owner
 shift 2
 if test "$1" = --env; then shift 2; fi
 test "$1 $2 $3" = 'BBBB /bin/sh -c'
 test "$6 $7" = '/dev/shm/.forj-exit-BBBB /app'
 printf '%s:%s' "$5" "$RESULT" > token
 if test "$RESULT" = disconnect; then exit 42; fi ;;
"exec BBBB")
 test -f owner
 if test "$RESULT" = unknown || test "$RESULT" = disconnect; then exit 9; fi
 /bin/cat token ;;`)
				t.Setenv("RESULT", result)
				cmd, handled, err := Dispatch(command, io.Discard)
				if !handled || cmd != nil {
					t.Fatalf("write escaped coordination: %v, %v, %v", cmd, handled, err)
				}
				calls, readErr := os.ReadFile("docker.log")
				if readErr != nil || strings.Count(string(calls), "ps -a ") != 1 || !strings.Contains(string(calls), "--no-trunc") {
					t.Fatalf("expected one full container snapshot: %s, %v", calls, readErr)
				}
				_, lockErr := os.Stat("owner")
				switch result {
				case "0":
					if err != nil || !os.IsNotExist(lockErr) {
						t.Fatalf("successful completion: %v, %v", err, lockErr)
					}
				case "42":
					if err == nil || !strings.Contains(err.Error(), "status 42") || !os.IsNotExist(lockErr) {
						t.Fatalf("failed completion: %v, %v", err, lockErr)
					}
				default:
					if !errors.Is(err, errAppExitUnconfirmed) || lockErr != nil || !strings.Contains(err.Error(), "kept forj-deploy-lock-shop-production") {
						t.Fatalf("unconfirmed write released lock: %v, %v", err, lockErr)
					}
					if result == "disconnect" {
						var exit ExitError
						if !errors.As(err, &exit) || exit.ExitCode() != 42 {
							t.Fatalf("lost Docker exit: %v", err)
						}
					}
				}
			})
		}
	}
}

// TestPortableAppInspection preserves safe reads even with an occupied host lock and managed state.
func TestPortableAppInspection(t *testing.T) {
	for _, command := range [][]string{{"about"}, {"about", "--json"}, {"route:list"}, {"migrate", "--dry-run"}, {"migrate", "--help"}, {"help", "migrate"}} {
		t.Run(strings.Join(command, " "), func(t *testing.T) {
			portableAppFixture(t, "")
			t.Setenv("PORTABLE_STATE", "present")
			if err := os.WriteFile("owner", []byte("other-operator"), 0600); err != nil {
				t.Fatal(err)
			}
			cmd, handled, err := Dispatch(command, io.Discard)
			if !handled || err != nil || cmd == nil || strings.Contains(strings.Join(cmd.Args, " "), appWriteScript) {
				t.Fatalf("inspection changed: %v, %v, %v", cmd, handled, err)
			}
			calls, err := os.ReadFile("docker.log")
			if err != nil || strings.Contains(string(calls), "volume ") {
				t.Fatalf("inspection accessed write coordination: %s, %v", calls, err)
			}
		})
	}
}

// TestPortableAppInterrupt verifies receipt confirmation after the CLI receives an interrupt.
func TestPortableAppInterrupt(t *testing.T) {
	const child = "FORJ_TEST_PORTABLE_SIGNAL"
	sig := os.Getenv(child)
	if sig != "INT" && sig != "TERM" {
		for _, signal := range []string{"INT", "TERM"} {
			t.Run(signal, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestPortableAppInterrupt$")
				cmd.Env = append(os.Environ(), child+"="+signal)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("interrupted portable CLI: %v\n%s", err, out)
				}
			})
		}
		return
	}
	for _, confirmed := range []bool{true, false} {
		t.Run(map[bool]string{true: "confirmed", false: "unconfirmed"}[confirmed], func(t *testing.T) {
			portableAppFixture(t, `"exec -i")
 test -f owner
 printf '%s:0' "$7" > token
 kill -`+sig+` "$PPID"
 exec /bin/sleep 5 ;;
"exec BBBB")
 test -f owner
 if test "$CONFIRMED" = false; then exit 9; fi
 /bin/cat token ;;`)
			t.Setenv("CONFIRMED", map[bool]string{true: "true", false: "false"}[confirmed])
			_, _, err := Dispatch([]string{"migrate"}, io.Discard)
			var exit ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != -1 {
				t.Fatalf("lost interrupted exit: %v", err)
			}
			_, lockErr := os.Stat("owner")
			if confirmed && !os.IsNotExist(lockErr) || !confirmed && (lockErr != nil || !errors.Is(err, errAppExitUnconfirmed)) {
				t.Fatalf("interrupted completion policy: %v, %v", lockErr, err)
			}
		})
	}
}

// TestCustomAppWriteBinding preserves operator-owned bindings and their image contracts.
func TestCustomAppWriteBinding(t *testing.T) {
	portableAppFixture(t, "")
	raw, err := os.ReadFile("forj.deploy.yml")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("forj.deploy.yml", []byte(strings.TrimPrefix(string(raw), compose.GeneratedHeader)), 0600); err != nil {
		t.Fatal(err)
	}
	cmd, handled, err := Dispatch([]string{"custom:write", "--help"}, io.Discard)
	if !handled || err != nil || cmd == nil || strings.Contains(strings.Join(cmd.Args, " "), appWriteScript) {
		t.Fatalf("operator-owned image contract changed: %v, %v, %v", cmd, handled, err)
	}
	calls, err := os.ReadFile("docker.log")
	if err != nil || strings.Contains(string(calls), "volume ") {
		t.Fatalf("custom binding took a host lock: %s, %v", calls, err)
	}
}
