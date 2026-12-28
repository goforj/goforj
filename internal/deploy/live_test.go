package deploy

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"goforj.dev/console"
	"goforj.dev/internal/compose"
	"goforj.dev/internal/descriptor"
	"goforj.dev/internal/testkit"
	"goforj.dev/project"
)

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
	for _, path := range []string{deploymentDir, filepath.Dir(releaseHistoryPath)} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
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

// TestSavedLifecycleChecksLiveRelease keeps an old checkout from stopping a newer release
// or starting a retired worker after a different checkout replaced it.
func TestSavedLifecycleChecksLiveRelease(t *testing.T) {
	lifecycleFixture(t)
	stack := handoffStack()
	if err := stack.bindSource(""); err != nil {
		t.Fatal(err)
	}
	build := strings.Repeat("a", 64)
	release := deploymentRelease{
		Project: stack.Name, Domain: stack.Domain, Daemon: "prod",
		ID: buildSetID(map[string]string{"app": build}), Apps: []string{"app"},
		Manifest: deploymentHeader + "services: {}\n",
	}
	if err := (deploymentHistory{}).record(release); err != nil {
		t.Fatal(err)
	}
	if err := release.writeDescriptors(); err != nil {
		t.Fatal(err)
	}
	run := func(op string) error {
		t.Helper()
		if op == "unroute" {
			return (&UnrouteCmd{}).Run(t.Context())
		}
		cmd, handled, err := Dispatch([]string{"use", "production", op}, io.Discard)
		if cmd != nil || !handled {
			t.Errorf("%s escaped the deployment lock", op)
		}
		return err
	}
	for _, op := range []string{"start", "restart", "stop", "down", "unroute"} {
		for _, worker := range []string{"", strings.Repeat("c", 64)} {
			t.Setenv("BUILD", strings.Repeat("b", 64))
			if worker != "" {
				t.Setenv("BUILD", build)
			}
			t.Setenv("WORKER", worker)
			if err := run(op); err == nil || !strings.Contains(err.Error(), "This checkout last deployed") {
				t.Errorf("%s accepted a changed release: %v", op, err)
			}
			for _, path := range []string{"owner", "changes"} {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatalf("unexpected %s after %s: %v", path, op, err)
				}
			}
		}
	}
	t.Setenv("WORKER", "")
	t.Setenv("BUILD", "failed")
	if err := run("stop"); err == nil || !strings.Contains(err.Error(), "proxy ps") {
		t.Fatalf("service inspection failed open: %v", err)
	}
	t.Setenv("BUILD", build)
	for _, op := range []string{"start", "restart", "stop", "down"} {
		if err := run(op); err != nil {
			t.Fatal(err)
		}
		calls, err := os.ReadFile("changes")
		if err != nil || !strings.HasSuffix(string(calls), " "+op+"\n") {
			t.Fatalf("missing %s inside lock: %s, %v", op, calls, err)
		}
	}
	release.Apps = append(release.Apps, "worker")
	release.Manifest = deploymentHeader + "services:\n  app:\n    labels:\n      dev.goforj.build: " + build + "\n"
	if err := (deploymentHistory{}).record(release); err != nil {
		t.Fatal(err)
	}
	if err := run("down"); err != nil {
		t.Fatalf("could not finish a partial shutdown: %v", err)
	}
	t.Setenv("BUILD", strings.Repeat("d", 64))
	if err := run("down"); err == nil || !strings.Contains(err.Error(), "live app service differs") {
		t.Fatalf("removed a different release during partial shutdown: %v", err)
	}
	if err := os.Remove(releaseHistoryPath); err != nil {
		t.Fatal(err)
	}
	if err := run("restart"); err == nil || !strings.Contains(err.Error(), "no matching release") {
		t.Fatalf("missing release history: %v", err)
	}
}

// TestPrivateStartWithoutHistory keeps a copied binding from replacing a newer build.
func TestPrivateStartWithoutHistory(t *testing.T) {
	lifecycleFixture(t)
	stack := handoffStack()
	stack.Domain = ""
	if err := stack.labelBuilds("old"); err != nil {
		t.Fatal(err)
	}
	if err := stack.publish(deploymentDir); err != nil {
		t.Fatal(err)
	}
	build := stack.Services["app"]["labels"].(map[string]string)[deploymentBuildLabel]
	binding := compose.Binding{Project: stack.Name, Files: []string{deploymentDir + "/compose.yaml"}}
	if err := os.Rename(binding.Files[0], "stack.yml"); err != nil {
		t.Fatal(err)
	}
	binding.Files[0] = "stack.yml"
	binding.EnvFile = deploymentDir + "/.env"
	if err := os.WriteFile(binding.EnvFile, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ live, want string }{
		{strings.Repeat("f", 64), "live app service differs"},
		{"failed", "proxy ps"},
		{build, ""},
	} {
		t.Setenv("BUILD", tc.live)
		started := false
		err := operateSaved(compose.WithDockerContext(t.Context(), "fixture"), binding, "up", nil, func(string) error {
			started = true
			return nil
		})
		if tc.want == "" {
			if err != nil || !started {
				t.Fatalf("up failed for a matching build: %v", err)
			}
		} else if started || err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("up with build %s: started=%t, err=%v", tc.live, started, err)
		}
		if _, err := os.Stat("owner"); !os.IsNotExist(err) {
			t.Fatalf("up leaked the host lock")
		}
	}
	if err := os.Remove(binding.Files[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := verifyTarget(t.Context(), binding, "up"); !os.IsNotExist(err) {
		t.Fatalf("accepted a missing manifest without release history: %v", err)
	}
}

// TestPortableLifecycle checks copied bundles with no checkout history against a newer App set.
func TestPortableLifecycle(t *testing.T) {
	lifecycleFixture(t)
	stack := handoffStack()
	if err := stack.labelBuilds("portable:app"); err != nil {
		t.Fatal(err)
	}
	appBuild := func() string { return stack.Services["app"]["labels"].(map[string]string)[deploymentBuildLabel] }
	t.Setenv("BUILD", appBuild())
	stack.addApp(descriptor.App{Name: "worker"}, project.Components{Jobs: true})
	if err := stack.labelBuilds("portable:app,worker"); err != nil {
		t.Fatal(err)
	}
	if err := stack.publish("."); err != nil {
		t.Fatal(err)
	}
	portable := func(args ...string) error {
		t.Helper()
		cmd, handled, err := Dispatch(args, io.Discard)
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
		stack := handoffStack()
		stack.addApp(descriptor.App{Name: "worker"}, project.Components{Jobs: true})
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
	stack := handoffStack()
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
	stack.addApp(descriptor.App{Name: "scheduler"}, project.Components{Scheduler: true})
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
	if h.matchesRollbackServices([]serviceStatus{app, worker}) {
		t.Fatal("accepted unreadable release")
	}
}

// TestDeploymentStaleCheckout exercises the actual status and rollback commands after another runner deploys.
func TestDeploymentStaleCheckout(t *testing.T) {
	t.Setenv("DOCKER_CONTEXT", "fixture")
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	for _, path := range []string{deploymentDir, filepath.Dir(releaseHistoryPath)} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write(".goforj.yml", "")
	write(deploymentDir+"/.env", "APP_KEY=fixture")
	write("docker", `#!/bin/sh
case "$1 $2" in
"info --format") echo prod;;
"volume create") echo "${4#*=}" > owner;;
"volume inspect") read -r owner <owner; echo "$owner";;
"volume rm") /bin/rm owner;;
"ps -aq") exit 0;;
"exec forj-ingress") case "$4" in
 list) echo "$ROUTES";;
 status) echo '{"issuer":"Lab","expires":"2027-01-01T00:00:00Z"}';;
 *) exit 8;;
 esac;;
"network inspect") echo '{"proxy":{"Name":"forj-ingress"},"abcdef":{"Name":"shop-app-1"}}';;
"ps -a") case "$*" in
 *'name=^/forj-'*) echo "$PROXY";;
 *'dev.goforj.build'*) test "$BUILD" != failed || exit 4; printf '{"service":"app","id":"abc","state":"running","status":"Up (healthy)","build":"%s"}\n' "$BUILD";;
 *) exit 5;;
 esac;;
*) echo "$1" >> unexpected; exit 6;;
esac`)
	stack := newDeploymentStack("shop")
	if err := stack.bindSource(""); err != nil {
		t.Fatal(err)
	}
	inputs, err := releaseInputs()
	if err != nil {
		t.Fatal(err)
	}
	build := strings.Repeat("c", 64)
	live := buildSetID(map[string]string{"app": build})
	b := deploymentRelease{Daemon: "prod", Project: "shop", Apps: []string{"app"}, Binding: deploymentHeader, Manifest: deploymentHeader + "services: {}\n", Inputs: inputs, ID: strings.Repeat("b", 64)}
	a := b
	a.ID = strings.Repeat("a", 64)
	a.Manifest += "\n"
	h := deploymentHistory{Active: a}
	if err := h.record(b); err != nil {
		t.Fatal(err)
	}
	h, err = readDeploymentHistory()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("BUILD", build)
	run := func(machine bool) string {
		t.Helper()
		return testkit.CaptureStdout(t, func() {
			if err := (&StatusCmd{JSON: machine}).Run(t.Context()); err != nil {
				t.Fatal(err)
			}
		})
	}
	output := run(false)
	if strings.Count(output, live[:12]) != 1 || strings.Count(output, "checkout that deployed") != 1 ||
		!strings.Contains(output, "Rollback unavailable for a different live release") || strings.Contains(output, "Rollback forj deploy:rollback") {
		t.Fatal(output)
	}
	var status deploymentStatus
	raw := run(true)
	if err := json.Unmarshal([]byte(raw), &status); err != nil || status.LiveRelease != live[:12] || status.Current.ID != b.ID[:12] || status.LiveState != "different" || status.RollbackAvailable || status.RollbackReason == "" || strings.Contains(raw, build) {
		t.Fatal(raw, err)
	}
	t.Setenv("PROXY", "running forj-ingress go-v1")
	t.Setenv("ROUTES", "[]")
	if raw := run(true); !strings.Contains(raw, `"ingress":"loopback"`) {
		t.Fatal(raw)
	}
	t.Setenv("ROUTES", `[{"project":"shop","domain":"shop.test","upstream":"shop-web:3000"}]`)
	var public deploymentStatus
	if raw := run(true); json.Unmarshal([]byte(raw), &public) != nil || public.Domain != "shop.test" || public.Ingress != "managed" || public.RouteState != "connected" || public.RollbackAvailable || !strings.Contains(public.RollbackReason, "domain differs") {
		t.Fatal(raw)
	}
	t.Setenv("PROXY", "")
	engine := deploymentEngine{id: "prod"}
	for _, value := range []string{build, "", "failed"} {
		t.Setenv("BUILD", value)
		err := (&RollbackCmd{}).Run(t.Context())
		if err == nil || value == build && !strings.Contains(err.Error(), live[:12]) {
			t.Fatalf("stale rollback: %v", err)
		}
		for _, path := range []string{"owner", "unexpected", deploymentDir + "/compose.yaml"} {
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("unexpected mutation %s: %v", path, err)
			}
		}
		current, err := h.forUpdate(t.Context(), engine, "shop", []string{"app"})
		if (err != nil) != (value == "failed") || current.Active.Project != "" || current.Previous.Project != "" {
			t.Fatalf("stale automatic recovery %v: %v", current, err)
		}
	}
	t.Setenv("BUILD", build)
	if _, err := (deploymentHistory{}).forUpdate(t.Context(), engine, "shop", []string{"admin"}); err == nil || !strings.Contains(err.Error(), "docker stop abc") {
		t.Fatalf("fresh checkout left the old App running: %v", err)
	}
	t.Run("FreshCheckout", func(t *testing.T) {
		var out strings.Builder
		original := deploymentProgress
		t.Cleanup(func() { deploymentProgress = original })
		deploymentProgress = console.New(console.Config{Stdout: &out, Stderr: &out})
		for _, value := range []string{"", build} {
			out.Reset()
			t.Setenv("BUILD", value)
			if _, err := (deploymentHistory{}).forUpdate(t.Context(), engine, "shop", []string{"app"}); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(out.String(), "cannot automatically restore") != (value != "") {
				t.Fatalf("unexpected recovery guidance for build %q: %s", value, out.String())
			}
		}
	})
	legacy := h
	legacy.Active.ID = ""
	if err := legacy.record(legacy.Active); err != nil {
		t.Fatal(err)
	}
	if err := legacy.Active.writeDescriptors(); err != nil {
		t.Fatal(err)
	}
	binding := compose.Binding{Project: "shop", Files: []string{deploymentDir + "/compose.yaml"}, EnvFile: deploymentDir + "/.env"}
	started := false
	activate := func(string) error { started = true; return nil }
	if err := operateSaved(t.Context(), binding, "up", nil, activate); err == nil || !strings.Contains(err.Error(), "cannot verify") || started {
		t.Fatalf("old history replaced a labeled release: %v", err)
	}
	t.Setenv("BUILD", "")
	if err := operateSaved(t.Context(), binding, "up", nil, activate); err != nil || !started {
		t.Fatalf("old bundle failed to start: %v", err)
	}
	t.Setenv("BUILD", build)
	h.Active.ID = live
	current, err := h.forUpdate(t.Context(), engine, "shop", []string{"app"})
	if err != nil || current.Active.ID != live || current.Previous.ID != a.ID {
		t.Fatalf("lost matching history: %v", err)
	}
	if err := h.record(h.Active); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(run(true)), &status); err != nil || status.LiveState != "current" || !status.RollbackAvailable {
		t.Fatal("matching rollback unavailable", err)
	}
	if text := run(false); strings.Count(text, live[:12]) != 1 || !strings.Contains(text, "Previous") {
		t.Fatalf("expected one live release and its predecessor: %s", text)
	}

	t.Run("history failure after a standalone rollback", func(t *testing.T) {
		testRollbackAfterHistoryFailure(t, h)
	})
}

// TestRestoredLocally requires healthy replicas and both generated files from the restored release.
func TestRestoredLocally(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	previous := deploymentRelease{ID: strings.Repeat("a", 64), Apps: []string{"app"}, Binding: "old binding", Manifest: "old manifest"}
	h := deploymentHistory{Active: deploymentRelease{ID: strings.Repeat("b", 64), Manifest: "new manifest"}, Previous: previous}
	services := []serviceStatus{{Service: "app", State: "running", Health: "healthy"}}
	if h.restoredLocally(previous.ID, services) {
		t.Fatal("missing descriptors accepted")
	}
	if err := previous.writeDescriptors(); err != nil {
		t.Fatal(err)
	}
	if !h.restoredLocally(previous.ID, services) || h.restoredLocally(previous.ID, nil) || h.restoredLocally(h.Active.ID, services) {
		t.Fatal("expected a complete live predecessor")
	}
	for _, replica := range []serviceStatus{
		{Service: "app", State: "running", Health: "unhealthy"},
		{Service: "app", State: "running", Health: "starting"},
		{Service: "app", State: "exited"},
		{Service: "app", State: "missing"},
	} {
		if h.restoredLocally(previous.ID, append(services, replica)) {
			t.Fatalf("accepted an unready replica: %+v", replica)
		}
	}
	for _, change := range []func(*deploymentHistory){
		func(h *deploymentHistory) { h.Active.ID = "" },
		func(h *deploymentHistory) { h.Previous.ID = "" },
		func(h *deploymentHistory) { h.Previous.ID = h.Active.ID },
		func(h *deploymentHistory) { h.Active.Manifest = previous.Manifest },
		func(h *deploymentHistory) { h.Previous.Binding = "other binding" },
		func(h *deploymentHistory) { h.Previous.Manifest = "other manifest" },
	} {
		changed := h
		change(&changed)
		if changed.restoredLocally(changed.Previous.ID, services) {
			t.Fatalf("accepted an unverified release: %+v", changed)
		}
	}
}

// testRollbackAfterHistoryFailure reuses the live checkout and its fake Docker host.
func testRollbackAfterHistoryFailure(t *testing.T, h deploymentHistory) {
	t.Helper()
	live := h.Active.ID
	// The daemon still reports the original release. Simulate its replacement
	// and restoration, with only the final history write interrupted.
	next := h.Active
	next.Manifest += "# second build\n"
	next.ID = strings.Repeat("e", 64)
	if err := h.record(next); err != nil {
		t.Fatal(err)
	}
	recorded, err := readDeploymentHistory()
	if err != nil {
		t.Fatal(err)
	}
	if err := next.writeDescriptors(); err != nil {
		t.Fatal(err)
	}
	if err := (&RollbackCmd{}).Run(t.Context()); err == nil || !strings.Contains(err.Error(), live[:12]) {
		t.Fatalf("adopted a live predecessor without local proof: %v", err)
	}
	if err := recorded.Previous.writeDescriptors(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(releaseHistoryPath, "last-history"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(releaseHistoryPath, 0700); err != nil {
		t.Fatal(err)
	}
	if err := recorded.recordRollback(); err == nil || !strings.Contains(err.Error(), "retry forj deploy:rollback") {
		t.Fatalf("expected a resumable history failure: %v", err)
	}
	if err := os.Remove(releaseHistoryPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename("last-history", releaseHistoryPath); err != nil {
		t.Fatal(err)
	}
	text := testkit.CaptureStdout(t, func() {
		if err := (&StatusCmd{}).Run(t.Context()); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.Contains(text, "finish the interrupted rollback") || strings.Contains(text, "Manage ") {
		t.Fatalf("wrong recovery command: %s", text)
	}
	previous := console.Default()
	t.Cleanup(func() { console.SetDefault(previous) })
	var report strings.Builder
	console.SetDefault(console.New(console.Config{Stdout: &report}))
	if err := (&RollbackCmd{}).Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(report.String(), live[:12]) || strings.Contains(report.String(), next.ID[:12]) {
		t.Fatalf("expected the restored release ID: %s", report.String())
	}
	saved, err := readDeploymentHistory()
	if err != nil || saved.Active.ID != live || saved.Previous.ID != next.ID {
		t.Fatalf("unexpected release history: %+v, %v", saved, err)
	}
	if _, err := os.Stat("unexpected"); !os.IsNotExist(err) {
		t.Fatal("recovery tried to change the running service")
	}
}
