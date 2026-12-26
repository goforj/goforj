package deploy

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"goforj.dev/internal/descriptor"
	"goforj.dev/project"
)

// handoffStack models an HTTP-only service behind a managed HTTPS endpoint.
func handoffStack() deploymentStack {
	s := newDeploymentStack("shop")
	s.Domain = "shop.example.com"
	s.addApp(descriptor.App{Name: project.DefaultAppName, Runtimes: []descriptor.Runtime{{DefaultPort: 3000}}}, project.Components{WebAPI: true})
	s.setImage("app", "./image", "amd64")
	return s
}

// TestHandoffEligibility protects stateful roles from a second concurrent instance.
func TestHandoffEligibility(t *testing.T) {
	for _, tc := range []struct {
		domain            string
		legacy, migration bool
		roles             []string
		allowed           bool
	}{
		{"shop.test", false, false, []string{"http"}, true},
		{"", false, false, []string{"http"}, false},
		{"shop.test", true, false, []string{"http"}, false},
		{"shop.test", false, true, []string{"http"}, false},
		{"shop.test", false, false, []string{"http", "worker"}, false},
		{"shop.test", false, false, []string{"http", "scheduler"}, false},
	} {
		s := handoffStack()
		s.Domain, s.legacyProxy = tc.domain, tc.legacy
		if tc.migration {
			s.Migrations = []string{"migrate_app"}
		}
		s.Roles["app"] = deploymentAppReport{Roles: tc.roles}
		if s.canOverlap() != tc.allowed {
			t.Fatalf("incorrect handoff decision for %+v", tc)
		}
	}
}

// TestHandoffLifecycle verifies ordering and recovery without mutating the user's Docker daemon.
func TestHandoffLifecycle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	const docker = `#!/bin/sh
set -eu
step() {
 echo "$1" >> "$ROOT/steps"
 if [ "$FAIL" = "$1" ]; then exit 1; fi
}
case "$*" in
"exec forj-ingress ingress list") step list; echo "$ROUTES";;
"ps -aq "*)
 step find
 if [ -e "$ROOT/exists" ]; then echo "$ID"; fi;;
"compose -p shop -f compose.yaml -f - run --build --no-deps --detach --name shop-handoff --label dev.goforj.handoff=shop app")
 test -z "${COMPOSE_FILE:-}"
 /bin/cat > "$ROOT/override"
 step start; : > "$ROOT/exists";;
"compose -p shop -f compose.yaml -f - run --no-deps --detach --name shop-handoff --label dev.goforj.handoff=shop --label $ROLLBACK_LABEL app")
 /bin/cat > "$ROOT/override"
 step reuse; : > "$ROOT/exists";;
"image tag forj.local/handoff:"*" shop-app")
 /usr/bin/grep -Fq "\"image\":\"$3\"" "$ROOT/override"
 step promote;;
"image rm --force --no-prune forj.local/handoff:"*)
 /usr/bin/grep -Fq "\"image\":\"$5\"" "$ROOT/override"
 step untag;;
"exec $ID /app health --url http://127.0.0.1:3000 --fail") step ready;;
"inspect "*) step status; echo 'exited (exit code 1)';;
"logs --tail 20 $ID") step logs; if [ "$LOGFAIL" = yes ]; then exit 1; fi;;
"exec forj-ingress ingress register "*shop-handoff:3000) step switch;;
"exec forj-ingress ingress register "*shop-web:3000) step publish; : > "$ROOT/published";;
"exec forj-ingress ingress drain --domain shop.example.com") step native-drain;;
"exec forj-ingress sh "*)
 step drain
 if [ "$FAIL" = final-drain ] && [ -e "$ROOT/published" ]; then exit 1; fi;;
"ps -q "*) step recover; echo "$HEALTHY";;
"stop $ID") step stop;;
"rm $ID") step remove; /bin/rm "$ROOT/exists";;
*) echo "Unexpected $*" >&2; exit 2;;
esac`
	const normal = "list find start find ready switch drain promote up publish drain stop remove"
	for _, tc := range []struct {
		mode, fail, steps string
		wantErr           bool
	}{
		{"replace", "", normal, false},
		{"rollback", "", strings.TrimSuffix(strings.Replace(normal, " start ", " reuse ", 1), " remove"), false},
		{"rollback", "stop", strings.TrimSuffix(strings.Replace(normal, " start ", " reuse ", 1), " remove"), true},
		{"native", "", strings.ReplaceAll(normal, " drain", " native-drain"), false},
		{"native", "native-drain", "list find start find ready switch native-drain", true},
		{"multiple", "", strings.Replace(normal, " promote up ", " deploy ", 1), false},
		{"first", "", "list deploy publish", false},
		{"override", "", "deploy publish", false},
		{"unchanged", "", "list find deploy publish", false},
		{"stale", "", "list find drain stop remove " + strings.TrimPrefix(normal, "list find "), false},
		{"retry", "", "list find drain deploy publish drain stop remove", false},
		{"retry-port", "", "list", true},
		{"retry-port-missing", "", "list", true},
		{"invalid", "", "list", true},
		{"ambiguous", "", "list find drain", true},
		{"lookup", "list", "list", true},
		{"lookup", "find", "list find", true},
		{"build", "start", "list find start", true},
		{"unhealthy", "ready", "list find start find ready status stop remove", true},
		{"verbose", "ready", "list find start find ready status logs stop remove", true},
		{"logfailure", "ready", "list find start find ready status logs stop remove", true},
		{"ambiguous-switch", "switch", "list find start find ready switch", true},
		{"stale", "drain", "list find drain", true},
		{"republished", "final-drain", strings.TrimSuffix(normal, " stop remove"), true},
		{"busy", "drain", "list find start find ready switch drain", true},
		{"promote", "promote", "list find start find ready switch drain promote recover", true},
		{"activation", "", "list find start find ready switch drain promote up recover", true},
		{"recovered", "", "list find start find ready switch drain promote up recover publish drain stop remove", true},
		{"unavailable", "publish", "list find start find ready switch drain promote up publish", true},
		{"cleanup", "stop", strings.TrimSuffix(normal, " remove"), true},
		{"cleanup", "remove", normal, true},
	} {
		t.Run(tc.mode+tc.fail, func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			t.Setenv("ROOT", root)
			t.Setenv("PATH", root)
			t.Setenv("COMPOSE_FILE", "unexpected")
			t.Setenv("FAIL", tc.fail)
			t.Setenv("ID", strings.Repeat("a", 64))
			t.Setenv("HEALTHY", "")
			t.Setenv("LOGFAIL", "no")
			if err := os.MkdirAll(deploymentDir, 0700); err != nil {
				t.Fatal(err)
			}
			write := func(path, body string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(body), 0700); err != nil {
					t.Fatal(err)
				}
			}
			write("docker", docker)
			routes := `[{"project":"shop","domain":"shop.example.com","upstream":"shop-web:3000"}]`
			previous := deploymentRelease{Daemon: "daemon", Project: "shop", Manifest: deploymentHeader + "old", Binding: deploymentHeader}
			next := previous
			next.Manifest = deploymentHeader + "new"
			t.Setenv("ROLLBACK_LABEL", next.rollbackLabel())
			stack := handoffStack()
			switch tc.mode {
			case "logfailure":
				t.Setenv("LOGFAIL", "yes")
			case "rollback":
				stack.rollbackState = &rollbackSwitch{image: "forj.local/handoff:prepared"}
			case "native":
				stack.nativeProxy = true
			case "multiple":
				stack.Services["worker"] = map[string]any{}
			case "first":
				routes = "[]"
			case "invalid":
				routes = "invalid"
			case "unchanged":
				next = previous
			case "override":
				write(deploymentDir+"/compose.override.yaml", "")
			case "stale":
				write("exists", "")
			case "retry":
				write("exists", "")
				routes = strings.ReplaceAll(routes, "shop-web", "shop-handoff")
			case "retry-port", "retry-port-missing":
				if tc.mode == "retry-port" {
					write("exists", "")
				}
				routes = strings.ReplaceAll(routes, "shop-web:3000", "shop-handoff:4000")
			case "ambiguous":
				write("exists", "")
				t.Setenv("ID", "abc\ndef")
			case "recovered":
				t.Setenv("HEALTHY", "restored")
			}
			t.Setenv("ROUTES", routes)
			verbose := tc.mode == "verbose" || tc.mode == "logfailure"
			err := stack.activateRouted(t.Context(), nil, previous, next, verbose, func(action string, prepared *exec.Cmd) error {
				if prepared != nil {
					t.Fatal("unexpected migration")
				}

				before, _ := os.ReadFile("steps")
				write("steps", string(before)+action+"\n")
				if tc.mode == "activation" || tc.mode == "recovered" {
					return errors.New("replacement failed")
				}
				return nil
			})
			log, _ := os.ReadFile("steps")
			if strings.HasPrefix(tc.mode, "retry-port") && (err == nil || !strings.Contains(err.Error(), "shop-handoff:4000") || !strings.Contains(err.Error(), "Restore the previous HTTP port")) {
				t.Fatalf("missing changed-port recovery guidance: %v", err)
			}
			if tc.fail == "ready" && (err == nil || !strings.Contains(err.Error(), "exit code 1") || strings.Contains(err.Error(), "--verbose") == verbose || strings.Contains(err.Error(), "read temporary App logs") != (tc.mode == "logfailure")) {
				t.Fatalf("unexpected startup diagnostics: %v", err)
			}
			want := tc.steps
			if strings.Contains(want, " start") {
				want += " untag"
				data, _ := os.ReadFile("override")
				if !strings.Contains(string(data), `"pull_policy":"never"`) {
					t.Fatalf("candidate could use an external image: %s", data)
				}
			}
			if tc.mode == "rollback" {
				data, _ := os.ReadFile("override")
				if !strings.Contains(string(data), `"image":"forj.local/handoff:prepared"`) {
					t.Fatalf("expected the previously inspected image: %s", data)
				}
			}
			if (err != nil) != tc.wantErr || strings.Join(strings.Fields(string(log)), " ") != want {
				t.Fatalf("got %s (%v), want %s", log, err, want)
			}
			if strings.HasSuffix(tc.fail, "drain") {
				serving := "shop-handoff"
				if tc.mode == "stale" || tc.mode == "republished" {
					serving = "shop-web"
				}
				for _, text := range []string{"HTTPS for shop.example.com points to " + serving, "Leave both containers in place", "retry the same command"} {
					if !strings.Contains(err.Error(), text) {
						t.Fatalf("drain failure missing %q: %v", text, err)
					}
				}
			}
		})
	}
}

// TestDeploymentRollbackApp requires explicit, recognized HTTP-only metadata before starting a second App.
func TestDeploymentRollbackApp(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	const docker = `#!/bin/sh
test "$*" = "compose -p shop -f compose.yaml -f - --progress quiet run --build --rm --no-deps -T app about --json" || exit 2
test "$REPORT" != failed || exit 3
echo "$REPORT"
`
	if err := os.WriteFile("docker", []byte(docker), 0700); err != nil {
		t.Fatal(err)
	}
	for report, want := range map[string]bool{
		"failed": false, "invalid": false, "{}": false,
		`{"app":"other","build":{"components":["http"]}}`:                                   false,
		`{"app":"app","build":{"components":["jobs"]}}`:                                     false,
		`{"app":"app","build":{"components":["http","jobs"]}}`:                              false,
		`{"app":"app","build":{"components":["scheduler","http"]}}`:                         false,
		`{"app":"app","build":{"components":["http","future-role"]}}`:                       false,
		`{"app":"app","build":{"components":["http","database"]}}`:                          false,
		`{"app":"app","build":{"components":["lighthouse","http","ui","metrics","cache"]}}`: true,
	} {
		t.Setenv("REPORT", report)
		stack := newDeploymentStack("shop")
		stack.Domain = "shop.test"
		if got := stack.checkRollbackApp(t.Context(), nil, "candidate"); got != want || stack.canOverlap() != want || (stack.rollbackState != nil && stack.rollbackState.image == "candidate") != want {
			t.Errorf("expected overlap %v for %s, got %v", want, report, got)
		}
	}
}
