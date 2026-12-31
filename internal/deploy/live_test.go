package deploy

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"runtime"
	"strings"
	"testing"

	"goforj.dev/internal/compose"
	"goforj.dev/internal/deploy/hoststate"
	"goforj.dev/internal/descriptor"
	"goforj.dev/internal/testkit"
	"goforj.dev/project"
)

// liveStack supplies an HTTP App for service identity and portable lifecycle checks.
func liveStack() deploymentStack {
	s := newDeploymentStack("shop")
	s.Domain = "shop.example.com"
	s.addApp(descriptor.App{Name: project.DefaultAppName, Runtimes: []descriptor.Runtime{{DefaultPort: 3000}}}, project.Components{WebAPI: true}, nil)
	s.setImage("app", "./image", "amd64")
	return s
}

// lifecycleFixture refuses Compose operations outside the Project lock.
func lifecycleFixture(t *testing.T) {
	t.Helper()
	t.Setenv("DOCKER_CONTEXT", "")
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("WORKER", "")
	t.Setenv("BUSY", "")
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
set -eu
if [ "$*" = "context show" ]; then echo fixture; exit 0; fi
test "$1 $2" = "--context fixture"
shift 2
case "$1 $2" in
  "info --format") echo prod;;
  "volume create") test "${BUSY:-}" != yes || exit 9; echo "${4#*=}" >owner;;
  "volume inspect") read -r value <owner; echo "$value";;
  "volume rm") /bin/rm owner;;
  "volume ls") test -f owner;;
  "ps -aq") test -f owner;;
  "ps -a")
    test -f owner || exit 10
    case "$4" in name=*) exit 0;; esac
    test "$BUILD" != failed || exit 11
    printf '{"service":"app","id":"abc","state":"exited","build":"%s"}\n' "$BUILD"
    if [ -n "$WORKER" ]; then printf '{"service":"worker","id":"def","state":"running","build":"%s"}\n' "$WORKER"; fi;;
  "compose --project-name") test -f owner || exit 11; echo "$*" >>changes;;
  "container inspect") echo go-v1;;
  "exec forj-ingress") echo "$*" >>changes;;
  "inspect -f") echo other;;
  *) exit 12;;
esac`
	if err := os.WriteFile("docker", []byte(docker), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(".goforj.yml", nil, 0600); err != nil {
		t.Fatal(err)
	}
}

// TestHostReleaseChecksLiveServices protects the saved host release even when
// another operator changes containers without updating the host record.
func TestHostReleaseChecksLiveServices(t *testing.T) {
	build := strings.Repeat("a", 64)
	other := strings.Repeat("b", 64)
	r := deploymentRelease{Project: "shop-production", releaseContext: releaseContext{target: "production"}, ID: buildSetID(map[string]string{"app": build}), Apps: []string{"app"},
		Manifest: "services: {app: {labels: {dev.goforj.build: " + build + "}}}"}
	for _, tc := range []struct {
		name     string
		services []serviceStatus
		want     string
	}{
		{"current", []serviceStatus{{Service: "app", State: "running", build: build}}, ""},
		{"stopped current", []serviceStatus{{Service: "app", State: "exited", build: build}}, ""},
		{"removed stack", []serviceStatus{{Service: "app", State: "missing"}}, ""},
		{"replaced app", []serviceStatus{{Service: "app", State: "running", build: other}}, "host is running"},
		{"retired worker", []serviceStatus{{Service: "app", State: "running", build: build}, {Service: "worker", State: "running", build: other}}, "host is running"},
		{"mixed replicas", []serviceStatus{{Service: "app", State: "running", build: build}, {Service: "app", State: "running", build: other}}, "cannot verify"},
		{"unlabeled replica", []serviceStatus{{Service: "app", State: "running"}}, "cannot verify"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := r.verifyServices(tc.services)
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("verify host release: %v", err)
			}
			if err != nil && !strings.Contains(err.Error(), "forj deploy:status --target production") {
				t.Fatalf("lost recovery target: %v", err)
			}
		})
	}
	r.Apps = []string{"app", "worker"}
	for _, label := range []string{build, other} {
		err := r.verifyServices([]serviceStatus{{Service: "app", State: "exited", build: label}, {Service: "worker", State: "missing"}})
		if (err != nil) != (label != build) || err != nil && !strings.Contains(err.Error(), "forj deploy:status --target production") {
			t.Fatalf("partial shutdown with surviving build %s: %v", label, err)
		}
	}
}

// TestPortableLifecycle checks copied bundles with no checkout history against a newer App set.
func TestPortableLifecycle(t *testing.T) {
	lifecycleFixture(t)
	stack := liveStack()
	if err := stack.labelBuilds("portable:app"); err != nil {
		t.Fatal(err)
	}
	appBuild := func() string { return stack.Services["app"]["labels"].(map[string]string)[deploymentBuildLabel] }
	t.Setenv("BUILD", appBuild())
	stack.addApp(descriptor.App{Name: "worker"}, project.Components{Jobs: true}, nil)
	if err := stack.labelBuilds("portable:app,worker"); err != nil {
		t.Fatal(err)
	}
	if err := stack.publish("."); err != nil {
		t.Fatal(err)
	}
	portable := func(args ...string) error {
		t.Helper()
		cmd, handled, err := Dispatch(append([]string{"--confirm", stack.Name}, args...), io.Discard)
		if !handled || cmd != nil {
			t.Fatalf("portable action escaped the host lock")
		}
		if _, statErr := os.Stat("owner"); !os.IsNotExist(statErr) {
			t.Fatal("portable action leaked its host lock")
		}
		return err
	}
	for _, args := range [][]string{{"start", "worker"}, {"up"}, {"up", "--build"}} {
		if err := portable(args...); err == nil || !strings.Contains(err.Error(), "live app service differs") {
			t.Fatalf("old bundle ran %v against a different release: %v", args, err)
		}
	}
	if _, err := os.Stat("changes"); !os.IsNotExist(err) {
		t.Fatal("stale bundle reached Compose")
	}
	if err := portable("deploy"); err != nil {
		t.Fatalf("explicit replacement failed: %v", err)
	}
	t.Setenv("BUSY", "yes")
	if err := portable("start", "worker"); err == nil || !strings.Contains(err.Error(), "deployment lock") {
		t.Fatal(err)
	}
	t.Setenv("BUSY", "")
	t.Setenv("BUILD", appBuild())
	if err := portable("up", "worker"); err != nil {
		t.Fatal(err)
	}
	if err := portable("start", "worker"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BUILD", "failed")
	if err := portable("start", "worker"); err == nil || !strings.Contains(err.Error(), "proxy ps") {
		t.Fatal(err)
	}
	if err := os.Remove("compose.yaml"); err != nil {
		t.Fatal(err)
	}
	if err := portable("start", "worker"); err == nil || !strings.Contains(err.Error(), "compose.yaml") {
		t.Fatal(err)
	}
}

// TestPartialServiceBuilds permits retired orphans but protects every service that Compose can start.
func TestPartialServiceBuilds(t *testing.T) {
	if err := checkServiceBuilds([]byte("services: ["), nil); err == nil {
		t.Fatal("accepted damaged service labels")
	}
	spec := []byte("services: {app: {labels: {dev.goforj.build: portable}}}")
	for _, tc := range []struct {
		service, state, build string
		refuse                bool
	}{
		{"old", "exited", "older", false},
		{"old", "running", "older", true},
		{"app", "exited", "older", true},
		{"app", "running", "portable", false},
		{"app", "running", "", true},
		{"app", "missing", "", false},
		{"override", "running", "", false},
		{portProxyService, "exited", "older", false},
	} {
		err := checkServiceBuilds(spec, []serviceStatus{{Service: tc.service, State: tc.state, build: tc.build}})
		if (err != nil) != tc.refuse {
			t.Errorf("%+v: %v", tc, err)
		}
	}
}

// TestPortProxyOwnership keeps the proxy's independent withdrawal flow from hiding a retired worker.
func TestPortProxyOwnership(t *testing.T) {
	for _, tc := range []struct {
		service, owner string
		proxy          bool
	}{
		{portProxyService, "shop", true},
		{portProxyService, "", false},
		{portProxyService, "other", false},
		{"worker", "shop", false},
	} {
		raw := `{"project":"shop","service":"` + tc.service + `","proxy":"` + tc.owner + `","state":"running","build":"older"}`
		rows, err := deploymentServices(raw, nil)
		if err != nil || len(rows) != 1 {
			t.Fatalf("parse service: %v, %v", rows, err)
		}
		if err := checkRetiredApps(rows, []string{"app"}, nil); (err == nil) != tc.proxy {
			t.Errorf("retiring %+v: %v", tc, err)
		}
		rows[0].State = "exited"
		if err := checkServiceBuilds([]byte("services: {}"), rows); (err != nil) != tc.proxy {
			t.Errorf("stopped service %+v: %v", tc, err)
		}
	}
}

// TestDeploymentBuildLabels keeps repeat deploys stable and scopes restarts to changed services.
func TestDeploymentBuildLabels(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	prepare := func(active deploymentRelease, build, setting string) (deploymentRelease, map[string]string) {
		t.Helper()
		stack := liveStack()
		stack.addApp(descriptor.App{Name: "worker"}, project.Components{Jobs: true}, nil)
		stack.setImage("worker", "./worker", "amd64")
		stack.setImage("app", build, "amd64")
		if err := stack.publishPorts([]string{"9000:3000/tcp"}); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(deploymentDir+"/.env", []byte("APP_KEY="+setting), 0600); err != nil {
			t.Fatal(err)
		}
		if err := stack.stampBuilds(active); err != nil {
			t.Fatal(err)
		}
		if err := stack.publish(deploymentDir); err != nil {
			t.Fatal(err)
		}
		release, err := stack.release("prod")
		if err != nil {
			t.Fatal(err)
		}
		builds := make(map[string]string)
		for _, service := range release.runtimeServices() {
			labels := stack.Services[service]["labels"].(map[string]string)
			if service == portProxyService && labels[portProxyLabel] != stack.Name {
				t.Fatal("missing transport ownership")
			}
			if !validDockerID(labels[deploymentBuildLabel]) {
				t.Fatal("missing build label")
			}
			builds[service] = labels[deploymentBuildLabel]
		}
		if !validDockerID(release.ID) || release.ID != buildSetID(builds) || release.summary().ID != release.ID[:12] ||
			strings.Contains(release.Manifest, setting) || strings.Contains(release.Manifest, release.Inputs) || strings.Contains(release.Manifest, release.Generation) {
			t.Fatal("unexpected release identity or private data in manifest")
		}
		return release, builds
	}
	a, aBuilds := prepare(deploymentRelease{}, "./a", "first-setting")
	repeat, _ := prepare(a, "./a", "first-setting")
	b, bBuilds := prepare(a, "./b", "first-setting")
	if repeat.Manifest != a.Manifest || repeat.ID != a.ID || a.ID == b.ID || aBuilds["app"] == bBuilds["app"] ||
		aBuilds["worker"] != bBuilds["worker"] || aBuilds[portProxyService] != bBuilds[portProxyService] {
		t.Fatal("changed unrelated services or failed to identify an edit")
	}
	c, _ := prepare(b, "./b", "second-setting")
	fresh, _ := prepare(deploymentRelease{}, "./b", "first-setting")
	if c.ID == b.ID || fresh.ID == b.ID {
		t.Fatal("unrelated checkout or changed production settings reused a release")
	}
	for _, apps := range [][]string{{"app"}, {"app", "other"}, {"app", "worker", "old"}} {
		previous := b
		previous.Apps = apps
		_, builds := prepare(previous, "./b", "first-setting")
		if builds["app"] == bBuilds["app"] {
			t.Fatalf("a checkout with Apps %v could still start its old services", apps)
		}
	}
	if err := os.Remove(deploymentDir + "/.env"); err != nil {
		t.Fatal(err)
	}
	stack := liveStack()
	if err := stack.stampBuilds(b); err == nil {
		t.Fatal("ignored missing settings")
	}
}

// TestDeploymentLiveSnapshot requires all replicas to agree and ignores jobs and Compose run.
func TestDeploymentLiveSnapshot(t *testing.T) {
	build := strings.Repeat("a", 64)
	other := strings.Repeat("b", 64)
	one := serviceStatus{Service: "app", State: "running", build: build}
	worker := serviceStatus{Service: "worker", State: "exited", build: other}
	expected := []string{"app", "worker"}
	id := buildSetID(map[string]string{"app": build, "worker": other})
	for _, tc := range []struct {
		services []serviceStatus
		state    string
	}{
		{nil, "missing"},
		{[]serviceStatus{one, {Service: "worker", State: "missing"}}, "incomplete"},
		{[]serviceStatus{one, {Service: "worker"}}, "unverified"},
		{[]serviceStatus{one, worker, {Service: "app", build: other}}, "mixed"},
		{[]serviceStatus{one, one, worker, {Service: "migrate_app"}}, ""},
	} {
		got, state := liveRelease(tc.services, expected)
		if state != tc.state || (state == "" && got != id) || (state != "" && got != "") {
			t.Fatalf("got %s %s, wanted %s", got, state, tc.state)
		}
	}
	raw := `{"service":"app","oneoff":"True","state":"running","build":"bad"}
{"service":"app","state":"running","build":"` + build + `"}`
	services, err := deploymentServices(raw, []string{"app"})
	if err != nil || len(services) != 1 || services[0].build != build {
		t.Fatalf("unexpected services %v: %v", services, err)
	}
	h := deploymentHistory{Active: deploymentRelease{ID: id, Apps: expected}, Previous: deploymentRelease{ID: other}}
	for _, tc := range []struct {
		id, state      string
		pending, allow bool
	}{
		{id, "", false, true}, {other, "", false, false}, {other, "", true, true}, {build, "", true, false},
		{"", "missing", true, true}, {"", "unverified", true, false}, {"", "mixed", false, false},
	} {
		if err := h.verifyLiveRollback(tc.id, tc.state, tc.pending, nil); (err == nil) != tc.allow {
			t.Errorf("%+v: %v", tc, err)
		}
	}
}

// TestDeploymentRetiredApps keeps a removed or renamed scheduler from quietly
// running alongside its replacement, without claiming unrelated Compose services.
func TestDeploymentRetiredApps(t *testing.T) {
	build := strings.Repeat("a", 64)
	planned := []string{"app", "new-worker"}
	original := []string{"app", "scheduler"}
	stack := newDeploymentStack("shop")
	stack.addApp(descriptor.App{Name: "scheduler"}, project.Components{Scheduler: true}, nil)
	portable := stack.Services["scheduler"]["labels"].(map[string]string)[deploymentBuildLabel]
	for _, tc := range []struct {
		name, service, state, label string
		previous                    []string
		refuse                      bool
	}{
		{"removed from a clean checkout", "scheduler", "running", build, nil, true},
		{"renamed", "old-worker", "restarting", build, original, true},
		{"changed to CLI only", "scheduler", "paused", portable, nil, true},
		{"legacy release", "scheduler", "running", "", original, true},
		{"explicitly stopped", "scheduler", "exited", build, original, false},
		{"still planned", "app", "running", build, original, false},
		{"custom service", "sidecar", "running", "", original, false},
		{"database", "database_app", "running", "", original, false},
		{"App named forj-ports", portProxyService, "running", build, original, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := serviceStatus{Service: tc.service, State: tc.state, ID: "abc123", build: tc.label}
			err := checkRetiredApps([]serviceStatus{svc}, planned, tc.previous)
			if (err != nil) != tc.refuse || err != nil && (!strings.Contains(err.Error(), tc.service) || !strings.Contains(err.Error(), "docker stop abc123")) {
				t.Fatalf("retirement decision: %v", err)
			}
		})
	}
	app := serviceStatus{Service: "app", State: "running", build: build}
	worker := serviceStatus{Service: "scheduler", State: "running", build: strings.Repeat("b", 64)}
	replicas := []serviceStatus{
		{Service: "scheduler", ID: "aaa", State: "running", build: build},
		{Service: "scheduler", ID: "bbb", State: "running", build: build},
		{Service: "old-worker", ID: "ccc", State: "running", build: build},
	}
	if err := checkRetiredApps(replicas, planned, original); err == nil || !strings.Contains(err.Error(), "docker stop aaa bbb ccc") || strings.Count(err.Error(), "scheduler") != 1 {
		t.Fatalf("missing combined retirement command: %v", err)
	}
	for _, state := range []string{"running", "exited"} {
		worker.State = state
		id, reason := liveRelease([]serviceStatus{app, worker}, []string{"app"})
		if reason != "" || (id == buildSetID(map[string]string{"app": build})) != (state == "exited") {
			t.Fatalf("unexpected live release with %s worker: %q %q", state, id, reason)
		}
	}
}

// TestDeploymentPartialRollback permits only a known handoff whose remaining
// replicas match the specific services in the two saved manifests.
func TestDeploymentPartialRollback(t *testing.T) {
	release := func(app, worker string) deploymentRelease {
		return deploymentRelease{
			ID:       buildSetID(map[string]string{"app": app, "worker": worker}),
			Apps:     []string{"app", "worker"},
			Manifest: "services:\n  app:\n    labels:\n      dev.goforj.build: " + app + "\n  worker:\n    labels:\n      dev.goforj.build: " + worker + "\n",
		}
	}
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	c, d := strings.Repeat("c", 64), strings.Repeat("d", 64)
	h := deploymentHistory{Active: release(a, b), Previous: release(c, d)}
	app := serviceStatus{Service: "app", State: "running", build: c}
	worker := serviceStatus{Service: "worker", State: "running", build: b}
	for _, tc := range []struct {
		name     string
		services []serviceStatus
		allow    bool
	}{
		{"one replaced", []serviceStatus{app, worker}, true},
		{"missing worker", []serviceStatus{app, {Service: "worker", State: "missing"}}, true},
		{"replicas mid-switch", []serviceStatus{app, worker, {Service: "worker", State: "running", build: d}}, true},
		{"custom service", []serviceStatus{app, worker, {Service: "cache", State: "running"}}, true},
		{"wrong App label", []serviceStatus{app, {Service: "worker", State: "running", build: a}}, false},
		{"third release", []serviceStatus{app, {Service: "worker", State: "running", build: strings.Repeat("e", 64)}}, false},
		{"unknown replica", []serviceStatus{app, worker, {Service: "app", State: "running"}}, false},
		{"extra managed App", []serviceStatus{app, worker, {Service: "cron", State: "running", build: a}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, state := liveRelease(tc.services, h.Active.Apps)
			for _, pending := range []bool{false, true} {
				if err := h.verifyLiveRollback(id, state, pending, tc.services); (err == nil) != (pending && tc.allow) {
					t.Fatalf("pending=%t, state=%q: %v", pending, state, err)
				}
			}
		})
	}
	h.Previous.Manifest = "services: ["
	if matchesReleases([]serviceStatus{app, worker}, h.Active, h.Previous) {
		t.Fatal("accepted unreadable release")
	}
}

// liveHostFixture permits changing the live snapshot independently of the
// saved host record, including failed Docker inspections.
func liveHostFixture(t *testing.T) *hostDeployment {
	t.Helper()
	h := fakeHost(t, `"ps -a")
 case "$4" in name=*) exit 0;; esac
 test "${FORJ_TEST_INSPECT_FAIL:-}" != yes || exit 8
 printf '%s' "${FORJ_TEST_SERVICES:-}"
 ;;
"compose --project-name")
 test -f owner
 echo "$*" >>changes
 ;;`)
	t.Setenv("FORJ_TEST_INSPECT_FAIL", "")
	t.Setenv("FORJ_TEST_SERVICES", `{"project":"shop-production","service":"app","id":"abc","state":"running","status":"Up (healthy)","build":"`+strings.Repeat("a", 64)+`"}`)
	return h
}

// TestInterruptedMigration protects a detached schema change after its original
// Docker wait client exits. A fresh operator can retry once the service stops.
func TestInterruptedMigration(t *testing.T) {
	h := liveHostFixture(t)
	ctx := compose.WithDockerContext(t.Context(), "fixture")
	pending := h.record.History.Active
	pending.Migrates = true
	pending.Binding += "migrations: [migrate_app]\n"
	h.record.Pending = &pendingRelease{Release: pending, Environment: h.record.Environment}
	writeFakeHost(t, h)
	if err := os.WriteFile("compose.yaml", []byte(pending.Manifest), 0600); err != nil {
		t.Fatal(err)
	}
	binding, err := compose.ParseBinding([]byte(pending.Binding))
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"running", "restarting", "paused"} {
		t.Setenv("FORJ_TEST_SERVICES", `{"service":"migrate_app","state":"`+state+`"}`)
		unlock, err := h.lock(ctx, lockDeploy)
		if err == nil || !strings.Contains(err.Error(), "migration migrate_app") || unlock != nil {
			t.Fatalf("managed deployment accepted %s migration: %v", state, err)
		}
		t.Run("portable-"+state, func(t *testing.T) {
			portableAppFixture(t, `"ps -a") case "$4" in name=*) exit 0;; esac; echo "$FORJ_TEST_SERVICES" ;;`)
			for _, op := range []string{"deploy", "up", "down"} {
				_, _, err := Dispatch([]string{"--confirm", binding.Project, op}, io.Discard)
				if err == nil || !strings.Contains(err.Error(), "migration migrate_app") {
					t.Fatalf("portable %s accepted %s migration: %v", op, state, err)
				}
			}
		})
	}
	if _, err := os.Stat("changes"); !os.IsNotExist(err) {
		t.Fatal("Compose changed a service during migration")
	}
	t.Setenv("FORJ_TEST_INSPECT_FAIL", "yes")
	if _, err := h.lock(ctx, lockDeploy); err == nil || !strings.Contains(err.Error(), "proxy ps") {
		t.Fatalf("accepted an unverified migration: %v", err)
	}
	t.Setenv("FORJ_TEST_INSPECT_FAIL", "")
	t.Setenv("FORJ_TEST_SERVICES", `{"service":"migrate_app","state":"exited"}
{"service":"migrate_unrelated","state":"running"}`)
	unlock, err := h.lock(ctx, lockDeploy)
	if err != nil {
		t.Fatalf("retry after completion: %v", err)
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	h.record.Pending.Release.Binding = "bad: ["
	writeFakeHost(t, h)
	if _, err := h.lock(ctx, lockDeploy); err == nil || !strings.Contains(err.Error(), "pending migration") {
		t.Fatalf("accepted an unreadable pending binding: %v", err)
	}
	if _, err := os.Stat("owner"); !os.IsNotExist(err) {
		t.Fatal("refusing a retry left the host locked")
	}
}

// TestHostRuntimeRejectsConcurrentUpdates rechecks the host record after an
// operator has resolved the release but before running a mutating command.
func TestHostRuntimeRejectsConcurrentUpdates(t *testing.T) {
	for _, operation := range []string{"start", "restart", "stop", "down"} {
		t.Run(operation, func(t *testing.T) {
			h := liveHostFixture(t)
			stale := *h
			h.record.Withdrawn = !h.record.Withdrawn
			writeFakeHost(t, h)
			ctx := compose.WithDockerContext(t.Context(), "fixture")
			cmd, err := stale.runtime(ctx, stale.managedCommand([]string{operation}, true, true), io.Discard)
			if cmd != nil || err == nil || !strings.Contains(err.Error(), "another operator changed") {
				t.Fatalf("concurrent %s reached runtime: %v", operation, err)
			}
			if stale.work != nil {
				t.Fatal("stale client restored production inputs")
			}
			// A fresh reader must acquire the lock after the rejected client exits.
			unlock, err := h.lock(ctx, lockDeploy)
			if err != nil {
				t.Fatalf("rejected client stranded its host lock: %v", err)
			}
			if err := unlock(); err != nil {
				t.Fatal(err)
			}
			calls, err := os.ReadFile("docker.log")
			if err != nil || strings.Contains(string(calls), "compose ") {
				t.Fatalf("stale operation reached Compose: %s, %v", calls, err)
			}
		})
	}
}

// TestHostLockRejectsDaemonSwap refuses the mutation before creating a lock
// volume on a daemon that changed after the destination was resolved.
func TestHostLockRejectsDaemonSwap(t *testing.T) {
	h := liveHostFixture(t)
	t.Setenv("FORJ_FAKE_DAEMON", "other")
	ctx := compose.WithDockerContext(t.Context(), "fixture")
	unlock, err := h.lock(ctx, lockDeploy)
	if unlock != nil || err == nil || !strings.Contains(err.Error(), "daemon") {
		t.Fatalf("accepted changed daemon: %v", err)
	}
	calls, err := os.ReadFile("docker.log")
	if err != nil || strings.Contains(string(calls), "volume create") {
		t.Fatalf("created a lock on an unverified daemon: %s, %v", calls, err)
	}
}

// TestHostUnlockRetainsUnconfirmedWriter prevents another operator from
// racing a helper whose cancellation has not been confirmed by the daemon.
func TestHostUnlockRetainsUnconfirmedWriter(t *testing.T) {
	h := &hostDeployment{destination: destination{project: "shop-production"}}
	for _, tc := range []struct {
		name         string
		runErr       error
		shouldUnlock bool
	}{
		{"success", nil, true},
		{"ordinary failure", errors.New("failed activation"), true},
		{"unconfirmed helper", hoststate.ErrCleanupUnconfirmed, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			unlocked := false
			err := h.unlock(tc.runErr, func() error { unlocked = true; return nil })
			if unlocked != tc.shouldUnlock || !errors.Is(err, tc.runErr) {
				t.Fatalf("unlocked=%t, err=%v", unlocked, err)
			}
		})
	}
}

// TestHostHistoryForUpdate refuses stale or unverifiable host snapshots and
// retains the predecessor only when the live services identify the saved release.
func TestHostHistoryForUpdate(t *testing.T) {
	for _, tc := range []struct {
		name, raw, want string
		retain          bool
	}{
		{"matching release", `{"service":"app","state":"running","build":"` + strings.Repeat("a", 64) + `"}`, "", true},
		{"changed release", `{"service":"app","state":"running","build":"` + strings.Repeat("c", 64) + `"}`, "host is running", false},
		{"unlabeled service", `{"service":"app","state":"running"}`, "cannot verify", false},
		{"mixed replicas", `{"service":"app","state":"running","build":"` + strings.Repeat("a", 64) + `"}
{"service":"app","state":"running","build":"` + strings.Repeat("c", 64) + `"}`, "cannot verify", false},
		{"removed stack", "", "", true},
		{"retired worker", `{"service":"app","state":"running","build":"` + strings.Repeat("a", 64) + `"}
{"service":"worker","id":"retired","state":"running","build":"` + strings.Repeat("c", 64) + `"}`, "docker stop retired", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := liveHostFixture(t)
			history := h.record.History
			history.Previous = history.Active
			history.Previous.ID = strings.Repeat("d", 64)
			t.Setenv("FORJ_TEST_SERVICES", tc.raw)
			ctx := compose.WithDockerContext(t.Context(), "fixture")
			current, err := (hostRecord{History: history}).forUpdate(ctx, h.engine, h.project, []string{"app"})
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("unsafe history accepted: %+v, %v", current, err)
				}
				return
			}
			if err != nil || (current.Active.ID != "") != tc.retain || tc.retain && current.Previous.ID != history.Previous.ID {
				t.Fatalf("unexpected recovery history: %+v, %v", current, err)
			}
		})
	}
	for _, ownership := range []string{"project", "daemon", "absent"} {
		t.Run("invalid history "+ownership, func(t *testing.T) {
			h := liveHostFixture(t)
			history := h.record.History
			switch ownership {
			case "project":
				history.Active.Project = "other-production"
			case "daemon":
				history.Active.Daemon = "other"
			case "absent":
				history = deploymentHistory{}
			}
			ctx := compose.WithDockerContext(t.Context(), "fixture")
			if _, err := (hostRecord{History: history}).forUpdate(ctx, h.engine, h.project, []string{"app"}); err == nil {
				t.Fatalf("accepted %s history for managed live services", ownership)
			}
		})
	}
	t.Run("first deployment", func(t *testing.T) {
		h := liveHostFixture(t)
		t.Setenv("FORJ_TEST_SERVICES", "")
		ctx := compose.WithDockerContext(t.Context(), "fixture")
		current, err := (hostRecord{}).forUpdate(ctx, h.engine, h.project, []string{"app"})
		if err != nil || current.Active.Project != "" || current.Previous.Project != "" {
			t.Fatalf("empty host cannot accept first deployment: %+v, %v", current, err)
		}
	})
	t.Run("inspection failure", func(t *testing.T) {
		h := liveHostFixture(t)
		t.Setenv("FORJ_TEST_INSPECT_FAIL", "yes")
		ctx := compose.WithDockerContext(t.Context(), "fixture")
		if _, err := h.record.forUpdate(ctx, h.engine, h.project, []string{"app"}); err == nil || !strings.Contains(err.Error(), "verify the release") {
			t.Fatalf("failed Docker inspection accepted: %v", err)
		}
	})
}

// TestHostStatusUsesAuthoritativeRelease reports the host record from a
// checkout with no generated descriptors and never exposes full build labels.
func TestHostStatusUsesAuthoritativeRelease(t *testing.T) {
	for _, mismatch := range []bool{false, true} {
		name := "current"
		if mismatch {
			name = "different"
		}
		t.Run(name, func(t *testing.T) {
			h := liveHostFixture(t)
			previous := h.record.History.Active
			priorBuild := strings.Repeat("d", 64)
			previous.Manifest = strings.ReplaceAll(previous.Manifest, strings.Repeat("a", 64), priorBuild)
			previous.ID = buildSetID(map[string]string{"app": priorBuild})
			h.record.History.Previous = previous
			writeFakeHost(t, h)
			build := strings.Repeat("a", 64)
			if mismatch {
				build = strings.Repeat("c", 64)
				t.Setenv("FORJ_TEST_SERVICES", `{"service":"app","state":"running","status":"Up (healthy)","build":"`+build+`"}`)
			}
			raw := testkit.CaptureStdout(t, func() {
				if err := (&StatusCmd{Target: h.name, JSON: true}).Run(t.Context()); err != nil {
					t.Fatal(err)
				}
			})
			var status deploymentStatus
			live := buildSetID(map[string]string{"app": build})
			if err := json.Unmarshal([]byte(raw), &status); err != nil || status.LiveState != name || status.LiveRelease != live[:12] || status.Current.ID != h.record.History.Active.ID[:12] || strings.Contains(raw, build) {
				t.Fatalf("unexpected host status: %s, %v", raw, err)
			}
			if status.RollbackAvailable == mismatch {
				t.Fatalf("rollback availability does not match the live host: %s", raw)
			}
			output := testkit.CaptureStdout(t, func() {
				if err := (&StatusCmd{Target: h.name}).Run(t.Context()); err != nil {
					t.Fatal(err)
				}
			})
			if strings.Count(output, live[:12]) != 1 || !strings.Contains(output, "Previous") {
				t.Fatalf("missing host release summary: %s", output)
			}
		})
	}
	t.Run("inspection failure", func(t *testing.T) {
		h := liveHostFixture(t)
		t.Setenv("FORJ_TEST_INSPECT_FAIL", "yes")
		if err := (&StatusCmd{Target: h.name, JSON: true}).Run(t.Context()); err == nil {
			t.Fatal("status ignored failed service inspection")
		}
	})
}

// TestHostRuntimeUsesVerifiedRelease keeps lifecycle commands inside the host
// lock and restores production descriptors only from the authoritative record.
func TestHostRuntimeUsesVerifiedRelease(t *testing.T) {
	for _, operation := range []string{"start", "restart", "stop", "down"} {
		t.Run(operation, func(t *testing.T) {
			h := liveHostFixture(t)
			ctx := compose.WithDockerContext(t.Context(), "fixture")
			cmd, err := h.runtime(ctx, h.managedCommand([]string{operation}, true, true), io.Discard)
			if cmd != nil || err != nil {
				t.Fatalf("run host %s: %v", operation, err)
			}
			calls, err := os.ReadFile("changes")
			if err != nil || !strings.HasSuffix(string(calls), " "+operation+"\n") {
				t.Fatalf("missing Compose %s inside lock: %s, %v", operation, calls, err)
			}
			if h.work == nil {
				t.Fatal("host descriptors were not materialized")
			}
			if _, err := os.Stat(h.work.dir); !os.IsNotExist(err) {
				t.Fatalf("production inputs survived the command: %v", err)
			}
			if _, err := os.Stat("owner"); !os.IsNotExist(err) {
				t.Fatalf("successful operation stranded host lock: %v", err)
			}
		})
	}
}

// TestHostRuntimeRefusesUnrecordedServices blocks lifecycle writes when the
// daemon's service labels no longer agree with its saved release record.
func TestHostRuntimeRefusesUnrecordedServices(t *testing.T) {
	for _, operation := range []string{"start", "restart", "stop", "down"} {
		t.Run(operation, func(t *testing.T) {
			h := liveHostFixture(t)
			t.Setenv("FORJ_TEST_SERVICES", `{"service":"app","state":"running","build":"`+strings.Repeat("c", 64)+`"}`)
			ctx := compose.WithDockerContext(t.Context(), "fixture")
			cmd, err := h.runtime(ctx, h.managedCommand([]string{operation}, true, true), io.Discard)
			if cmd != nil || err == nil || !strings.Contains(err.Error(), "host is running") {
				t.Fatalf("unrecorded %s reached runtime: %v", operation, err)
			}
			if h.work != nil {
				t.Fatal("unverified live state restored production inputs")
			}
			for _, path := range []string{"owner", "changes"} {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatalf("failed operation left %s: %v", path, err)
				}
			}
		})
	}
	t.Run("inspection failure", func(t *testing.T) {
		h := liveHostFixture(t)
		t.Setenv("FORJ_TEST_INSPECT_FAIL", "yes")
		ctx := compose.WithDockerContext(t.Context(), "fixture")
		if _, err := h.runtime(ctx, h.managedCommand([]string{"stop"}, true, true), io.Discard); err == nil || !strings.Contains(err.Error(), "proxy ps") {
			t.Fatalf("failed service inspection accepted: %v", err)
		}
		if _, err := os.Stat("owner"); !os.IsNotExist(err) {
			t.Fatalf("inspection failure stranded host lock: %v", err)
		}
	})
}

// TestHostLockReleasesAfterUnreadableRecord preserves serialization when the
// host record cannot be read and permits retry after its integrity is restored.
func TestHostLockReleasesAfterUnreadableRecord(t *testing.T) {
	h := liveHostFixture(t)
	if err := os.WriteFile("host.state", []byte("damaged record"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := compose.WithDockerContext(t.Context(), "fixture")
	unlock, err := h.lock(ctx, lockDeploy)
	if unlock != nil || err == nil {
		t.Fatalf("accepted unreadable record: %v", err)
	}
	if _, err := os.Stat("owner"); !os.IsNotExist(err) {
		t.Fatalf("unreadable record stranded host lock: %v", err)
	}
	writeFakeHost(t, h)
	unlock, err = h.lock(ctx, lockDeploy)
	if err != nil {
		t.Fatalf("could not retry after restoring host record: %v", err)
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
}

// TestHostRuntimeInspectionKeepsSecretsOnHost avoids restoring credentials or
// loading development Compose files for read-only lifecycle inspections.
func TestHostRuntimeInspectionKeepsSecretsOnHost(t *testing.T) {
	for _, operation := range []string{"ps", "logs"} {
		t.Run(operation, func(t *testing.T) {
			h := liveHostFixture(t)
			ctx := compose.WithDockerContext(t.Context(), "fixture")
			cmd, err := h.runtime(ctx, h.managedCommand([]string{operation}, true, true), io.Discard)
			if err != nil || cmd == nil {
				t.Fatalf("inspect host release: %v", err)
			}
			input, err := io.ReadAll(cmd.Stdin)
			if err != nil || string(input) != "services:\n    app:\n        image: scratch\n" || h.work != nil {
				t.Fatalf("inspection restored production inputs: %s, %v", input, err)
			}
			args := strings.Join(cmd.Args, " ")
			if !strings.Contains(args, "--env-file "+os.DevNull+" --file - "+operation) {
				t.Fatalf("inspection can load development Compose files: %s", args)
			}
			if _, err := os.Stat("owner"); !os.IsNotExist(err) {
				t.Fatalf("read-only command acquired a host lock: %v", err)
			}
		})
	}
}

// TestPendingDeploymentRetry accepts a partial activation only when the
// host record identifies every surviving replica by service and build.
func TestPendingDeploymentRetry(t *testing.T) {
	build := strings.Repeat("c", 64)
	for _, tc := range []struct {
		name                                       string
		first, rollback, foreign, wrongOwner, want bool
	}{
		{name: "first readiness failure", first: true, want: true},
		{name: "interrupted update", want: true},
		{name: "rejected unrelated first release", first: true, foreign: true},
		{name: "rejected unrelated update", foreign: true},
		{name: "rejected different owner", wrongOwner: true},
		{name: "rollback must use rollback recovery", rollback: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := liveHostFixture(t)
			release := h.record.History.Active
			release.Manifest = strings.ReplaceAll(release.Manifest, strings.Repeat("a", 64), build)
			release.ID = buildSetID(map[string]string{"app": build})
			if tc.wrongOwner {
				release.Daemon = "other"
			}
			h.record.Pending = &pendingRelease{Release: release, Rollback: tc.rollback}
			live := build
			if tc.foreign {
				live = strings.Repeat("d", 64)
			}
			rows := `{"service":"app","state":"restarting","build":"` + live + `"}`
			if tc.first {
				h.record.History = deploymentHistory{}
			} else {
				rows += "\n" + os.Getenv("FORJ_TEST_SERVICES")
			}
			t.Setenv("FORJ_TEST_SERVICES", rows)
			ctx := compose.WithDockerContext(t.Context(), "fixture")
			history, err := h.record.forUpdate(ctx, h.engine, h.project, []string{"app"})
			if (err == nil) != tc.want || err == nil && history.Active.ID != h.record.History.Active.ID {
				t.Fatalf("retry=%t, history=%s, error=%v", tc.want, history.Active.ID, err)
			}
		})
	}
}
