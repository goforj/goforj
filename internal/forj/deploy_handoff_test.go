package forj

import (
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"

	"goforj.dev/project"
)

// handoffStack models an HTTP-only service behind a managed HTTPS endpoint.
func handoffStack() deploymentStack {
	s := newDeploymentStack("shop")
	s.Domain = "shop.example.com"
	s.addApp(ProjectDescribeApp{Name: project.DefaultAppName, Runtimes: []ProjectDescribeRuntime{{DefaultPort: 3000}}}, project.Components{WebAPI: true}, "./image", "amd64")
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
"compose -p shop -f compose.yaml run --build --no-deps --detach --name shop-handoff --label dev.goforj.handoff=shop app")
 test -z "${COMPOSE_FILE:-}"
 step start; : > "$ROOT/exists";;
"exec $ID /app health --url http://127.0.0.1:3000 --fail") step ready;;
"inspect "*) step status; echo exited;;
"exec forj-ingress ingress register "*shop-handoff:3000) step switch;;
"exec forj-ingress ingress register "*shop-web:3000) step publish;;
"exec forj-ingress ingress drain --domain shop.example.com") step native-drain;;
"exec forj-ingress sh "*) step drain;;
"ps -q "*) step recover; echo "$HEALTHY";;
"stop $ID") step stop;;
"rm $ID") step remove; /bin/rm "$ROOT/exists";;
*) echo "Unexpected $*" >&2; exit 2;;
esac`
	const normal = "list find start find ready switch drain up publish drain stop remove"
	for _, tc := range []struct {
		mode, fail, steps string
		wantErr           bool
	}{
		{"replace", "", normal, false},
		{"native", "", strings.ReplaceAll(normal, " drain", " native-drain"), false},
		{"native", "native-drain", "list find start find ready switch native-drain", true},
		{"multiple", "", strings.Replace(normal, " up ", " deploy ", 1), false},
		{"first", "", "list deploy publish", false},
		{"override", "", "deploy publish", false},
		{"unchanged", "", "list find deploy publish", false},
		{"stale", "", "list find drain stop remove " + strings.TrimPrefix(normal, "list find "), false},
		{"retry", "", "list find drain deploy publish drain stop remove", false},
		{"invalid", "", "list", true},
		{"ambiguous", "", "list find drain", true},
		{"lookup", "list", "list", true},
		{"lookup", "find", "list find", true},
		{"build", "start", "list find start", true},
		{"unhealthy", "ready", "list find start find ready status stop remove", true},
		{"ambiguous-switch", "switch", "list find start find ready switch", true},
		{"busy", "drain", "list find start find ready switch drain", true},
		{"activation", "", "list find start find ready switch drain up recover", true},
		{"recovered", "", "list find start find ready switch drain up recover publish drain stop remove", true},
		{"unavailable", "publish", "list find start find ready switch drain up publish", true},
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
			stack := handoffStack()
			switch tc.mode {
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
			case "ambiguous":
				write("exists", "")
				t.Setenv("ID", "abc\ndef")
			case "recovered":
				t.Setenv("HEALTHY", "restored")
			}
			t.Setenv("ROUTES", routes)
			err := stack.activateRouted(t.Context(), nil, previous, next, func(action string) error {
				before, _ := os.ReadFile("steps")
				write("steps", string(before)+action+"\n")
				if tc.mode == "activation" || tc.mode == "recovered" {
					return errors.New("replacement failed")
				}
				return nil
			})
			log, _ := os.ReadFile("steps")
			if (err != nil) != tc.wantErr || strings.Join(strings.Fields(string(log)), " ") != tc.steps {
				t.Fatalf("got %s (%v), want %s", log, err, tc.steps)
			}
		})
	}
}
