package deploy

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"goforj.dev/internal/compose"
)

// TestBundleOwnership covers every stack change even when the bundle's
// manifest and the live service have the same build identifier.
func TestBundleOwnership(t *testing.T) {
	for _, operation := range []string{"deploy", "deploy --publish none", "up", "start", "stop", "restart", "down", "migrate"} {
		t.Run(operation, func(t *testing.T) {
			portableAppFixture(t, "")
			t.Setenv("PORTABLE_STATE", "present")
			args := append([]string{"--confirm", "shop-production"}, strings.Fields(operation)...)
			cmd, handled, err := Dispatch(args, io.Discard)
			if err == nil || !handled || cmd != nil || !strings.Contains(err.Error(), "has managed deployment state") {
				t.Fatalf("managed release allowed %s: %v, %v", operation, cmd, err)
			}
			log, err := os.ReadFile("docker.log")
			trace := string(log)
			lock, check, unlock := strings.Index(trace, "volume create"), strings.Index(trace, "volume ls"), strings.Index(trace, "volume rm")
			if err != nil || lock < 0 || check <= lock || unlock <= check || strings.Contains(trace, " compose ") ||
				strings.Contains(trace, " exec ") || strings.Contains(trace, " ps ") {
				t.Fatalf("unexpected actions during ownership refusal: %s, %v", log, err)
			}
			if _, err := os.Stat("owner"); !os.IsNotExist(err) {
				t.Fatalf("ownership refusal left a lock: %v", err)
			}
		})
	}
}

// TestBundleConfirmation keeps unattended consent bound to the Project,
// before taking the lock or starting a command named by the App.
func TestBundleConfirmation(t *testing.T) {
	portableAppFixture(t, "")
	t.Setenv("DOCKER_CONTEXT", "fixture")
	for _, line := range []string{"--confirm", "--confirm shop-production", "--confirm=wrong down", "--confirm shop-staging restart"} {
		if cmd, handled, err := Dispatch(strings.Fields(line), io.Discard); !handled || cmd != nil || err == nil || !strings.Contains(err.Error(), "forj --confirm shop-production COMMAND") {
			t.Fatalf("did not reject %q: %v, %v", line, cmd, err)
		}
	}
	for _, line := range []string{"deploy", "up", "restart", "down", "app migrate", "custom:write --private=unlisted"} {
		_, stderr, err := captureUseOutput(t, func() error {
			_, _, err := Dispatch(strings.Fields(line), io.Discard)
			return err
		})
		if err == nil || !strings.Contains(err.Error(), "For automation use forj --confirm shop-production ") ||
			!strings.Contains(stderr, `[bundle] shop-production · Docker context "fixture"`) || strings.Contains(stderr+err.Error(), "unlisted") {
			t.Fatalf("unexpected approval for %s: %q, %v", line, stderr, err)
		}
	}
	var help strings.Builder
	if _, _, err := Dispatch([]string{"down", "--help"}, &help); err != nil || !strings.Contains(help.String(), "forj --confirm shop-production down") {
		t.Fatalf("missing unattended syntax: %s, %v", help.String(), err)
	}
	for _, tc := range []struct{ words, want string }{
		{"", "--confirm"}, {"--confirm", "shop-production"}, {"--confirm shop-production", "restart"},
		{"--confirm=shop-production up", "--build"}, {"--confirm wrong", ""},
	} {
		got, handled := Completions(strings.Fields(tc.words))
		if !handled || tc.want == "" && len(got) > 0 || tc.want != "" && !slices.Contains(got, tc.want) {
			t.Errorf("completion for %q: %v, %v", tc.words, got, handled)
		}
	}
	if _, err := os.Stat("docker.log"); !os.IsNotExist(err) {
		t.Fatalf("confirmation or help contacted Docker: %v", err)
	}
}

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
			cmd, handled, err := Dispatch([]string{"--confirm", "shop-production", "migrate"}, io.Discard)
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
				cmd, handled, err := Dispatch(append([]string{"--confirm=shop-production"}, command...), io.Discard)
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
					var exit ExitError
					if !errors.As(err, &exit) || exit.ExitCode() != 42 || !strings.Contains(err.Error(), "status 42") || !os.IsNotExist(lockErr) {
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
			_, _, err := Dispatch([]string{"--confirm", "shop-production", "migrate"}, io.Discard)
			var exit ExitError
			// CommandContext kills the client, while the receipt determines lock release.
			if !errors.As(err, &exit) || exit.ExitCode() != 137 {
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
