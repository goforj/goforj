package deploy

import (
	"context"
	"errors"
	"maps"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"

	"goforj.dev/internal/descriptor"
	"goforj.dev/project"
)

// handoffStack models an HTTP-only service behind a managed HTTPS endpoint.
func handoffStack() deploymentStack {
	s := newDeploymentStack("shop")
	s.Domain = "shop.example.com"
	s.addApp(descriptor.App{Name: project.DefaultAppName, Runtimes: []descriptor.Runtime{{DefaultPort: 3000}}}, project.Components{WebAPI: true}, nil)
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
		if (s.handoffExclusion(false) == "") != tc.allowed {
			t.Fatalf("incorrect handoff decision for %+v", tc)
		}
	}
}

// TestHandoffDNSBoundaries preserves overlap without giving distinct Projects the same temporary DNS label.
func TestHandoffDNSBoundaries(t *testing.T) {
	seen := make(map[string]bool)
	for _, size := range []int{55, 56, 59, 60, 63, 64, 128} {
		stack := handoffStack()
		stack.Name = strings.Repeat("x", size)
		name, label := stack.handoffIdentity()
		if len(name) > 63 || !dnsLabel.MatchString(name) || label != "dev.goforj.handoff="+stack.Name || seen[name] {
			t.Fatalf("invalid or shared handoff identity for %d characters: %q, %q", size, name, label)
		}
		seen[name] = true
		again, _ := stack.handoffIdentity()
		if name != again || (name == stack.Name+"-handoff") != (size <= 55) || stack.handoffExclusion(false) != "" {
			t.Fatalf("unstable identity or incorrect overlap for %d characters: %q", size, name)
		}
		stack.Name = stack.Name[:size-1] + "y"
		other, _ := stack.handoffIdentity()
		if other == name {
			t.Fatalf("Projects with a shared prefix reused %q", name)
		}
	}
	stack := handoffStack()
	stack.Name = strings.Repeat("x", 29) + "-" + strings.Repeat("y", 29)
	name, _ := stack.handoffIdentity()
	if !dnsLabel.MatchString(name) {
		t.Fatalf("truncated prefix produced an invalid DNS label: %q", name)
	}
}

// TestHandoffImages ensures independent services cannot overwrite one another's build or rollback tags.
func TestHandoffImages(t *testing.T) {
	stack := handoffStack()
	release := deploymentRelease{Apps: []string{"app", "admin", "worker"}, Publish: "9000:3000/tcp"}
	images, tags := stack.handoffImages(release)
	if len(images) != 4 || len(tags) != len(images) {
		t.Fatalf("expected one private tag per image: %v, cleanup %v", images, tags)
	}
	seen := make(map[string]bool)
	for i, name := range []string{"admin", "worker", "forj-ports", "app"} {
		image := images[i]
		if image.service != name || !strings.HasPrefix(image.tag, "forj.local/handoff:") || !slices.Contains(tags, image.tag) || seen[image.tag] {
			t.Fatalf("shared or unmanaged image tag: %v, cleanup %v", images, tags)
		}
		seen[image.tag] = true
	}
	app := images[3]
	stack.rollbackState = &rollbackSwitch{image: app.tag}
	images, tags = stack.handoffImages(release)
	if len(images) != 4 || images[3] != app || len(tags) != 3 || slices.Contains(tags, app.tag) {
		t.Fatalf("rollback lost ownership of the inspected image: %v, cleanup %v", images, tags)
	}
	images, tags = migratedHTTPStack().handoffImages(deploymentRelease{Apps: []string{"app"}})
	if len(tags) != 1 || !slices.Equal(images, []serviceImage{{"app", tags[0]}}) {
		t.Fatalf("migration and App must run the same build: %v, cleanup %v", images, tags)
	}
}

// TestHandoffLifecycle verifies ordering and recovery without mutating the user's Docker daemon.
func TestHandoffLifecycle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	const docker = `#!/bin/sh
set -eu
test "$1" = --host && test "$2" = ssh://docker@fixture.test
shift 2
step() {
 echo "$1" >> "$ROOT/steps"
 if [ "$FAIL" = "edit-$1" ]; then echo 'services: {}' > "$ROOT/deploy/production/compose.override.yaml"; fi
 if [ "$FAIL" = "$1" ]; then exit 1; fi
 if [ "$FAIL" = "lost-$1" ]; then exit 255; fi
 if [ "$FAIL" = "cancel-$1" ]; then : > "$ROOT/changing"; exec /bin/sleep 10; fi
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
"compose -p shop -f compose.yaml -f - run --no-deps --detach --name shop-handoff --label dev.goforj.handoff=shop app")
 /usr/bin/cmp "$ROOT/override" -
 step start; : > "$ROOT/exists";;
"compose -p shop -f compose.yaml -f - run --no-deps --detach --name shop-handoff --label dev.goforj.handoff=shop --label $ROLLBACK_LABEL app")
 /bin/cat > "$ROOT/override"
 step reuse; : > "$ROOT/exists";;
"compose -p shop -f compose.yaml -f - build $BUILDS")
 test -n "$SIBLINGS"
 test -z "${COMPOSE_FILE:-}"
 /bin/cat > "$ROOT/override"
 step siblings;;
"image tag forj.local/handoff:"*" shop-"*)
 /usr/bin/grep -Fq "\"${4#shop-}\":{\"image\":\"$3\"" "$ROOT/override"
 if [ "$4" = shop-app ]; then step promote; else step "${4#shop-}"; fi;;
"image rm --force --no-prune forj.local/handoff:"*)
 shift 4
 for tag in "$@"; do /usr/bin/grep -Fq "\"image\":\"$tag\"" "$ROOT/override"; done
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
"container inspect "*" $ID") echo 65;;
"stop $ID") step stop;;
"rm $ID") step remove; /bin/rm "$ROOT/exists";;
*) echo "Unexpected $*" >&2; exit 2;;
esac`
	const normal = "list find start find ready switch drain promote up publish drain stop remove"
	const multiple = "list find siblings start find ready switch drain worker scheduler "
	const rollback = "list find siblings reuse find ready switch drain worker scheduler "
	for _, tc := range []struct {
		mode, fail, steps string
		wantErr           bool
	}{
		{"replace", "", normal, false},
		{"replace", "lost-switch", "list find start find ready switch", true},
		{"replace", "lost-promote", "list find start find ready switch drain promote", true},
		{"replace", "lost-publish", "list find start find ready switch drain promote up publish", true},
		{"replace", "cancel-switch", "list find start find ready switch", true},
		{"replace", "cancel-promote", "list find start find ready switch drain promote", true},
		{"replace", "cancel-publish", "list find start find ready switch drain promote up publish", true},
		{"long", "", normal, false},
		{"rollback-long", "", strings.TrimSuffix(strings.Replace(normal, " start ", " reuse ", 1), " remove"), false},
		{"replace", "edit-ready", "list find start find ready stop remove", true},
		{"replace", "edit-drain", "list find start find ready switch drain recover", true},
		{"multiple", "edit-siblings", "list find siblings untag", true},
		{"rollback", "", strings.TrimSuffix(strings.Replace(normal, " start ", " reuse ", 1), " remove"), false},
		{"rollback", "stop", strings.TrimSuffix(strings.Replace(normal, " start ", " reuse ", 1), " remove"), true},
		{"rollback", "switch", "list find reuse find ready switch", true},
		{"rollback", "drain", "list find reuse find ready switch drain", true},
		{"rollback", "promote", "list find reuse find ready switch drain promote deploy recover", true},
		{"rollback", "publish", "list find reuse find ready switch drain promote up publish", true},
		{"native", "", strings.ReplaceAll(normal, " drain", " native-drain"), false},
		{"native", "native-drain", "list find start find ready switch native-drain", true},
		{"multiple", "", multiple + "promote up publish drain stop remove", false},
		{"ports", "", "list find siblings start find ready switch drain forj-ports promote up publish drain stop remove", false},
		{"multiple-ports", "", multiple + "forj-ports promote up publish drain stop remove", false},
		{"multiple-ports", "siblings", "list find siblings untag", true},
		{"rollback-multiple", "", rollback + "promote up publish drain stop untag", false},
		{"rollback-multiple-ports", "", rollback + "forj-ports promote up publish drain stop untag", false},
		{"retry-multiple", "", "list find drain deploy publish drain stop remove", false},
		{"retry-multiple-ports", "", "list find drain deploy publish drain stop remove", false},
		{"recovered-multiple", "", multiple + "promote up deploy recover publish drain stop remove", true},
		{"first", "", "list deploy publish", false},
		{"first", "edit-list", "list", true},
		{"override", "", "deploy publish", false},
		{"unchanged", "", "list find deploy publish", false},
		{"stale", "", "list find drain stop remove " + strings.TrimPrefix(normal, "list find "), false},
		{"retry", "", "list find drain deploy publish drain stop remove", false},
		{"retry-port", "", "list", true},
		{"retry-port-missing", "", "list", true},
		{"retry-port-rollback", "", "list", true},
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
		{"promote", "promote", "list find start find ready switch drain promote deploy recover", true},
		{"disconnected", "", "list find start find ready switch drain promote up", true},
		{"activation", "", "list find start find ready switch drain promote up deploy recover", true},
		{"recovered", "", "list find start find ready switch drain promote up deploy recover publish drain stop remove", true},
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
			t.Setenv("SIBLINGS", "")
			if err := os.MkdirAll(deploymentDir, 0700); err != nil {
				t.Fatal(err)
			}
			write := func(path, body string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(body), 0700); err != nil {
					t.Fatal(err)
				}
			}
			projectName := "shop"
			if strings.Contains(tc.mode, "long") {
				projectName = strings.Repeat("x", 128)
			}
			identity := deploymentStack{Name: projectName}
			handoff, _ := identity.handoffIdentity()
			fixture := strings.NewReplacer("shop.example.com", "shop.example.com", "shop-web", webAlias(projectName), "shop-handoff", handoff, "shop", projectName)
			write("docker", fixture.Replace(docker))
			if tc.mode == "override" {
				write(deploymentDir+"/compose.override.yaml", "")
			}
			routes := `[{"project":"shop","domain":"shop.example.com","upstream":"shop-web:3000"}]`
			previous := deploymentRelease{Daemon: "daemon", Project: projectName, Manifest: deploymentHeader + "services: {}", Binding: deploymentHeader, Inputs: fixtureReleaseInputs(t)}
			routes = fixture.Replace(routes)
			// Spare capacity exposes accidental in-place filtering of the historical App list.
			apps := []string{"app", "worker", "scheduler", "untouched"}
			if strings.Contains(tc.mode, "multiple") {
				previous.Apps = apps[:3]
			} else {
				previous.Apps = []string{"app"}
			}
			if strings.Contains(tc.mode, "ports") {
				previous.Publish = "9000:app:3000/tcp"
			}
			next := previous
			next.Manifest = deploymentHeader + "services: {app: {build: ./image-new}}"
			t.Setenv("ROLLBACK_LABEL", next.rollbackLabel())
			stack := handoffStack()
			stack.Name = projectName
			if strings.Contains(tc.mode, "multiple") {
				stack.addApp(descriptor.App{Name: "worker"}, project.Components{Jobs: true}, nil)
				stack.addApp(descriptor.App{Name: "scheduler"}, project.Components{Scheduler: true}, nil)
			}
			if strings.Contains(tc.mode, "ports") {
				if err := stack.publishPorts([]string{previous.Publish}); err != nil {
					t.Fatal(err)
				}
			}
			var siblings []string
			if strings.Contains(tc.mode, "multiple") {
				siblings = []string{"worker", "scheduler"}
			}
			if strings.Contains(tc.mode, "ports") {
				siblings = append(siblings, "forj-ports")
			}
			t.Setenv("SIBLINGS", strings.Join(siblings, " "))
			if !strings.HasPrefix(tc.mode, "rollback") {
				siblings = append(siblings, "app")
			}
			t.Setenv("BUILDS", strings.Join(siblings, " "))
			switch tc.mode {
			case "logfailure":
				t.Setenv("LOGFAIL", "yes")
			case "rollback", "rollback-long", "rollback-multiple", "rollback-multiple-ports":
				stack.rollbackState = &rollbackSwitch{image: "forj.local/handoff:prepared"}
			case "native":
				stack.nativeProxy = true
			case "first":
				routes = "[]"
			case "invalid":
				routes = "invalid"
			case "unchanged":
				next = previous
			case "stale":
				write("exists", "")
			case "retry", "retry-multiple", "retry-multiple-ports":
				write("exists", "")
				routes = strings.ReplaceAll(routes, "shop-web", "shop-handoff")
			case "retry-port", "retry-port-missing", "retry-port-rollback":
				if tc.mode == "retry-port" {
					write("exists", "")
				}
				if tc.mode == "retry-port-rollback" {
					stack.rollbackState = &rollbackSwitch{image: "forj.local/handoff:prepared"}
				}
				routes = strings.ReplaceAll(routes, "shop-web:3000", "shop-handoff:4000")
			case "ambiguous":
				write("exists", "")
				t.Setenv("ID", "abc\ndef")
			case "recovered", "recovered-multiple":
				t.Setenv("HEALTHY", "restored")
			}
			t.Setenv("ROUTES", routes)
			verbose := tc.mode == "verbose" || tc.mode == "logfailure"
			previousDescriptors, nextDescriptors := previous.descriptors(), next.descriptors()
			args := []string{"--host", "ssh://docker@fixture.test"}
			history := deploymentHistory{Active: previous}
			ctx := t.Context()
			if strings.HasPrefix(tc.fail, "cancel-") {
				ctx = interruptedWriteContext(t, "cancel")
			}
			err := history.deploy(ctx, args, &stack, next, verbose, func(_ context.Context, _ deploymentRelease, action string) error {
				before, _ := os.ReadFile("steps")
				write("steps", string(before)+action+"\n")
				if tc.mode == "disconnected" {
					return errDockerExitUnconfirmed
				}
				if action == "up" && (tc.mode == "activation" || strings.HasPrefix(tc.mode, "recovered")) {
					return errors.New("replacement failed")
				}
				return nil
			})
			log, _ := os.ReadFile("steps")
			if err != nil && !tc.wantErr {
				t.Fatalf("handoff failed after %s: %v", log, err)
			}
			if !slices.Equal(apps, []string{"app", "worker", "scheduler", "untouched"}) || !maps.Equal(previous.descriptors(), previousDescriptors) || !maps.Equal(next.descriptors(), nextDescriptors) {
				t.Fatal("handoff mutated a release descriptor")
			}
			if tc.mode == "disconnected" && (!errors.Is(err, errDockerExitUnconfirmed) || !strings.Contains(err.Error(), "Kept shop-handoff for HTTPS")) {
				t.Fatalf("lost handoff recovery instructions after disconnect: %v", err)
			}
			if tc.fail == "siblings" && (err == nil || !strings.Contains(err.Error(), "build replacement services: Docker Compose failed")) {
				t.Fatalf("missing sibling build diagnostics: %v", err)
			}
			if strings.HasPrefix(tc.fail, "edit-") && (err == nil || !strings.Contains(err.Error(), "compose.override.yaml")) {
				t.Fatalf("missing production settings diagnostics: %v", err)
			}
			if strings.HasPrefix(tc.mode, "retry-port") && (err == nil || !strings.Contains(err.Error(), "shop-handoff:4000") || !strings.Contains(err.Error(), "Restore the previous HTTP port")) {
				t.Fatalf("missing changed-port recovery guidance: %v", err)
			}
			if tc.fail == "switch" || tc.fail == "promote" || tc.fail == "publish" || tc.mode == "activation" || strings.HasPrefix(tc.mode, "retry-port") {
				command := "forj deploy"
				if stack.rollbackState != nil {
					command = "forj deploy:rollback"
				}
				if err == nil || !strings.Contains(err.Error(), "retry "+command) || stack.rollbackState == nil && strings.Contains(err.Error(), "forj deploy:rollback") {
					t.Fatalf("missing recovery advice for %s: %v", command, err)
				}
			}
			if tc.fail == "ready" && (err == nil || !strings.Contains(err.Error(), "exit code 1") || strings.Contains(err.Error(), "--verbose") == verbose || strings.Contains(err.Error(), "read temporary App logs") != (tc.mode == "logfailure")) {
				t.Fatalf("unexpected startup diagnostics: %v", err)
			}
			want := tc.steps
			if strings.HasPrefix(tc.fail, "lost-") || strings.HasPrefix(tc.fail, "cancel-") {
				if !errors.Is(err, errDockerExitUnconfirmed) {
					t.Fatalf("handoff lost its interrupted result: %v", err)
				}
			}
			if strings.Contains(want, " start") {
				if tc.mode != "disconnected" && !strings.HasPrefix(tc.fail, "lost-") && !strings.HasPrefix(tc.fail, "cancel-") {
					want += " untag"
				}
				data, _ := os.ReadFile("override")
				if !strings.Contains(string(data), `"pull_policy":"never"`) {
					t.Fatalf("candidate could use an external image: %s", data)
				}
			}
			if strings.HasPrefix(tc.mode, "rollback") {
				data, _ := os.ReadFile("override")
				if !strings.Contains(string(data), `"image":"forj.local/handoff:prepared"`) {
					t.Fatalf("expected the previously inspected image: %s", data)
				}
			}
			if (err != nil) != tc.wantErr || strings.Join(strings.Fields(string(log)), " ") != want {
				t.Fatalf("got %s (%v), want %s", log, err, want)
			}
			switch tc.fail {
			case "drain", "native-drain", "final-drain":
				serving := "shop-handoff"
				if tc.mode == "stale" || tc.mode == "republished" {
					serving = "shop-web"
				}
				retry := "forj deploy"
				if tc.mode == "rollback" {
					retry = "forj deploy:rollback"
				}
				for _, text := range []string{"HTTPS for shop.example.com points to " + serving, "Leave both containers in place", "retry " + retry + " after active requests finish"} {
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
		`{"app":"Team Shop","build":{"components":["http"]}}`:                               true,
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
		stack.Services["app"] = map[string]any{"environment": map[string]string{"FORJ_APP": "app"}}
		if got, err := stack.checkRollbackApp(t.Context(), nil, "candidate", nil); err != nil || got != want || (stack.handoffExclusion(false) == "") != want || (stack.rollbackState != nil && stack.rollbackState.image == "candidate") != want {
			t.Errorf("expected overlap %v for %s, got %v", want, report, got)
		}
	}
	t.Setenv("REPORT", `{"app":"app","build":{"components":["http"]}}`)
	for _, selector := range []string{"", "worker"} {
		stack := handoffStack()
		stack.Services["app"]["environment"] = map[string]string{"FORJ_APP": selector}
		if allowed, err := stack.checkRollbackApp(t.Context(), nil, "candidate", nil); allowed || err != nil {
			t.Fatalf("display name authorized an unverified process %q", selector)
		}
	}
}

// TestHandoffRecoveryTarget keeps one-off retries from falling back to a different personal selection.
func TestHandoffRecoveryTarget(t *testing.T) {
	h := fakeHost(t, "")
	h.name = "stage-east"
	if err := h.workingFiles(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.work.close(); err != nil {
			t.Error(err)
		}
	})
	stack := deploymentStack{work: h.work}
	if got := stack.handoffRetryCommand(); got != "forj deploy --target stage-east" {
		t.Fatal(got)
	}
	stack.rollbackState = &rollbackSwitch{}
	if got := stack.handoffRetryCommand(); got != "forj deploy:rollback --target stage-east" {
		t.Fatal(got)
	}
	if err := (&Cmd{Target: h.name, Ingress: "external"}).resolveTarget(deploymentTarget{Domain: "stage.test"}); err == nil || !strings.Contains(err.Error(), "forj deploy:unroute --target stage-east") {
		t.Fatalf("missing target for HTTPS withdrawal: %v", err)
	}
}
