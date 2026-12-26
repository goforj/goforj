package deploy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"goforj.dev/internal/compose"
	"goforj.dev/internal/descriptor"
	"goforj.dev/internal/testkit"
	"goforj.dev/project"
)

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
		{"ports handled separately", portProxyService, "running", build, original, false},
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
	if !strings.Contains(output, live[:12]) || !strings.Contains(output, "different") || strings.Contains(output, "Rollback forj deploy:rollback") {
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
	legacy := h
	legacy.Active.ID = ""
	if err := legacy.record(legacy.Active); err != nil {
		t.Fatal(err)
	}
	if err := legacy.Active.writeDescriptors(); err != nil {
		t.Fatal(err)
	}
	binding := compose.Binding{Project: "shop", EnvFile: deploymentDir + "/.env"}
	started := false
	activate := func(string) error { started = true; return nil }
	if err := startSaved(t.Context(), binding, "up", activate); err == nil || !strings.Contains(err.Error(), "cannot verify") || started {
		t.Fatalf("old history replaced a labeled release: %v", err)
	}
	t.Setenv("BUILD", "")
	if err := startSaved(t.Context(), binding, "up", activate); err != nil || !started {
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
}
