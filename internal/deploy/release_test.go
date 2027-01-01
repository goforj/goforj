package deploy

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestDeploymentRejectedCandidate preserves the bundle that backs the live route when activation never begins.
func TestDeploymentRejectedCandidate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("docker", []byte("#!/bin/sh\necho 'route unavailable' >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	stack := handoffStack()
	active := deploymentRelease{Daemon: "prod", Project: stack.Name, Domain: stack.Domain, Manifest: deploymentHeader + "old compose", Binding: deploymentHeader + "old binding"}
	next := active
	next.Manifest, next.Binding = deploymentHeader+"new compose", deploymentHeader+"new binding"
	for _, compatible := range []bool{true, false} {
		history := deploymentHistory{Active: active}
		want := active
		if !compatible {
			history.Active.Daemon = "other"
			want = next
		}
		if err := next.writeDescriptors(); err != nil {
			t.Fatal(err)
		}
		err := history.deploy(t.Context(), nil, &stack, next, false, runOnHost("", false))
		if err == nil || !strings.Contains(err.Error(), "route unavailable") {
			t.Fatalf("did not preserve rejection: %v", err)
		}
		for name, body := range map[string]string{"compose.yaml": want.Manifest, "forj.deploy.yml": want.Binding} {
			if got, err := os.ReadFile(filepath.Join(deploymentDir, name)); err != nil || string(got) != body {
				t.Fatalf("compatible=%v: %s = %s, %v", compatible, name, got, err)
			}
		}
	}
	if err := os.Remove(filepath.Join(deploymentDir, "compose.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(deploymentDir, "compose.yaml"), 0700); err != nil {
		t.Fatal(err)
	}
	err := (deploymentHistory{Active: active}).deploy(t.Context(), nil, &stack, next, false, runOnHost("", false))
	if err == nil || !strings.Contains(err.Error(), "route unavailable") || !strings.Contains(err.Error(), "compose.yaml") {
		t.Fatalf("missing restore failure: %v", err)
	}
}

// rollbackFixtureImage matches the content-addressed directory produced by a portable render.
func rollbackFixtureImage() string {
	return fmt.Sprintf("image-%x", sha256.Sum256([]byte("FROM scratch"+"binary")))
}

// TestDeploymentRollbackBuilds verifies that status and rollback both identify a missing or altered App.
func TestDeploymentRollbackBuilds(t *testing.T) {
	t.Chdir(t.TempDir())
	build := rollbackFixtureImage()
	dir := filepath.Join(deploymentDir, build)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(deploymentDir, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(".env", "KEY=value")
	inputs, err := (*releaseWork)(nil).inputs()
	if err != nil {
		t.Fatal(err)
	}
	r := deploymentRelease{Project: "shop", Daemon: "prod", Apps: []string{"app", "admin"}, Inputs: inputs, Binding: deploymentHeader,
		Manifest: deploymentHeader + "services:\n  app: {image: managed-elsewhere}\n  admin: {build: ./" + build + "}\n"}
	h := deploymentHistory{Active: r, Previous: r}
	target := deploymentTarget{Project: r.Project}
	h.Active.ID = strings.Repeat("a", 64)
	check := func(missing string) {
		t.Helper()
		err := h.checkRollback(target)
		if missing == "" {
			if err != nil {
				t.Fatalf("rollback unavailable: %v", err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "admin") || !strings.Contains(filepath.ToSlash(err.Error()), missing) {
			t.Fatalf("expected recovery step for %s: %v", missing, err)
		}
	}
	check(build + "/Dockerfile")
	write(build+"/Dockerfile", "FROM scratch")
	check(build + "/app")
	write(build+"/app", "")
	check(build + "/app")
	write(build+"/app", "binary")
	check("")
	write(build+"/app", "edited")
	check("has changed")
	write(build+"/app", "binary")
	write(build+"/Dockerfile", "FROM alpine")
	check("has changed")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := r.restore(ctx, nil, nil, runOnHost("", false)); err == nil || !strings.Contains(err.Error(), "has changed") {
		t.Fatalf("automatic recovery accepted a changed build: %v", err)
	}
	if _, err := os.Stat(filepath.Join(deploymentDir, "compose.yaml")); !os.IsNotExist(err) {
		t.Fatalf("replaced the Compose file before checking the build: %v", err)
	}
	h.Previous.Manifest = deploymentHeader + "services: ["
	if err := h.checkRollback(target); err == nil || !strings.Contains(err.Error(), "read saved Compose manifest") {
		t.Fatalf("expected invalid saved manifest: %v", err)
	}
	write("compose.override.yaml", "services: {}")
	if err := r.checkBuildFiles(); err != nil {
		t.Fatalf("unexpected checks on operator-managed images: %v", err)
	}
}

// TestHostRecordPromotion preserves a distinct rollback target when the same revision is redeployed.
func TestHostRecordPromotion(t *testing.T) {
	first := deploymentRelease{Project: "shop", Daemon: "daemon", Manifest: deploymentHeader + "first", Binding: deploymentHeader + "binding", Apps: []string{"app"}}
	initial := deploymentHistory{Active: first}
	if err := initial.checkRollback(deploymentTarget{Project: "shop"}); err == nil || !strings.Contains(err.Error(), "only one release") || !strings.Contains(err.Error(), "forj deploy:status") {
		t.Fatalf("first release: %v", err)
	}
	second := first
	second.Manifest = deploymentHeader + "second"
	record := hostRecord{}
	for _, next := range []deploymentRelease{first, second, second} {
		record.Pending = &pendingRelease{Release: next, Environment: []byte("KEY=value"), Override: []byte("services: {}")}
		record.promote()
		if record.Pending != nil || string(record.Environment) != "KEY=value" || string(record.Override) != "services: {}" {
			t.Fatalf("pending state not consumed: %+v", record)
		}
	}
	h := record.History
	if h.Previous.Manifest != first.Manifest || h.Active.Manifest != second.Manifest || !h.Active.canAutomaticallyRestore(h.Previous) {
		t.Fatalf("unexpected history: %+v", h)
	}
	for _, change := range []func(*deploymentRelease){
		func(r *deploymentRelease) { r.Daemon = "other" },
		func(r *deploymentRelease) { r.Migrates = true },
		func(r *deploymentRelease) { r.Project = "other" },
		func(r *deploymentRelease) { r.Domain = "other.example" },
		func(r *deploymentRelease) { r.Inputs = "updated" },
		func(r *deploymentRelease) { r.Apps = []string{"other"} },
		func(r *deploymentRelease) { r.Manifest = "user-defined" },
		func(r *deploymentRelease) { r.Binding = "user-defined" },
	} {
		candidate := first
		change(&candidate)
		if candidate.canAutomaticallyRestore(second) {
			t.Fatal("accepted incompatible rollback")
		}
	}
	third := second
	third.Inputs = "updated"
	record.Pending = &pendingRelease{Release: third, Environment: []byte("KEY=updated"), Rollback: true}
	record.promote()
	if record.History.Previous.Inputs != second.Inputs || record.History.Active.Inputs != third.Inputs || record.Pending != nil || string(record.Environment) != "KEY=updated" || record.Override != nil {
		t.Fatalf("changed settings not promoted: %+v", record)
	}
}

// TestDeploymentReleaseInputs ensures rollback state excludes raw production values.
func TestDeploymentReleaseInputs(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := (*releaseWork)(nil).inputs(); err == nil {
		t.Fatal("accepted missing .env")
	}
	stack := newDeploymentStack("shop")
	stack.Services["migrate_app"] = map[string]any{}
	if err := stack.publish(deploymentDir); err != nil {
		t.Fatal(err)
	}
	first, err := stack.release("daemon")
	if err != nil || !first.Migrates {
		t.Fatalf("migration missing: %v", err)
	}
	if err := os.WriteFile(deploymentDir+"/compose.override.yaml", []byte("services: {}"), 0600); err != nil {
		t.Fatal(err)
	}
	if value, err := (*releaseWork)(nil).inputs(); err != nil || value == first.Inputs {
		t.Fatalf("missed updated override: %v", err)
	}
}

// TestDeploymentRollbackStack recovers routing only from a managed release with an explicit HTTP port.
func TestDeploymentRollbackStack(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	release := deploymentRelease{Project: "shop", Domain: "shop.test", Manifest: deploymentHeader + `services:
  app:
    environment: {API_HTTP_PORT: "8135"}
  reports: {}`}
	s := release.rollbackStack()
	if s == nil || s.Domain != release.Domain || len(s.Services) != 2 || s.Services["app"]["environment"].(map[string]string)["API_HTTP_PORT"] != "8135" || s.handoffExclusion(false) == "" {
		t.Fatalf("rollback must still verify the compiled roles: %+v", s)
	}
	for _, edit := range []func(*deploymentRelease){
		func(r *deploymentRelease) { r.Domain = "" },
		func(r *deploymentRelease) { r.Migrates = true },
		func(r *deploymentRelease) { r.Manifest = "broken" },
		func(r *deploymentRelease) { r.Manifest = "services: {}" },
		func(r *deploymentRelease) { r.Manifest = strings.Replace(r.Manifest, "8135", "0", 1) },
		func(r *deploymentRelease) { r.Manifest = strings.Replace(r.Manifest, "8135", "65536", 1) },
	} {
		changed := release
		edit(&changed)
		if changed.rollbackStack() != nil {
			t.Fatalf("unexpected handoff for %+v", changed)
		}
	}
	if err := os.WriteFile(deploymentDir+"/compose.override.yaml", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if release.rollbackStack() == nil {
		t.Fatal("the operator's checkout changed host-only inspection")
	}
	release.work = &releaseWork{dir: deploymentDir}
	if release.rollbackStack() != nil {
		t.Fatal("custom Compose file allowed duplicate processes")
	}
}

// TestDeploymentRollbackInterrupted protects a healthy bundle when ingress becomes unavailable after the role check.
func TestDeploymentRollbackInterrupted(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	t.Setenv("ROOT", dir)
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	const docker = `#!/bin/sh
case "$*" in
"container inspect "*" forj-ingress") echo go-v1;;
"compose -p shop "*"app about --json")
 echo '{"app":"app","build":{"components":["lighthouse","http"]}}';;
"exec forj-ingress ingress list") echo "ingress unavailable" >&2;exit 1;;
"image rm --force --no-prune forj.local/handoff:"*) : >"$ROOT/removed";;
*) exit 2;;
esac`
	if err := os.WriteFile("docker", []byte(docker), 0700); err != nil {
		t.Fatal(err)
	}
	active := deploymentRelease{Daemon: "docker", Project: "shop", Domain: "shop.test", Binding: deploymentHeader, Manifest: deploymentHeader + "active"}
	h := deploymentHistory{Active: active, Previous: active}
	h.Previous.Manifest = deploymentHeader + "services: {app: {environment: {FORJ_APP: app, API_HTTP_PORT: '3000'}}}"
	committed := false
	commit := func(context.Context) error { committed = true; return nil }
	if err := h.rollback(t.Context(), "", nil, rollbackSwitch{}, commit); err == nil || !strings.Contains(err.Error(), "ingress unavailable") {
		t.Fatalf("rollback: %v", err)
	}
	if committed {
		t.Fatal("committed an interrupted rollback")
	}
	if _, err := os.Stat("removed"); err != nil {
		t.Fatal("temporary tag was left behind")
	}
	if got, err := os.ReadFile(deploymentDir + "/compose.yaml"); err != nil || string(got) != active.Manifest {
		t.Fatalf("expected active manifest, got %s (%v)", got, err)
	}
}

// TestDeploymentRollbackRoute prevents rollback from taking over unrelated HTTPS routes.
func TestDeploymentRollbackRoute(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell fixture")
	}
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("PATH", root)
	target := deploymentRelease{Project: "shop", Manifest: "services: {app: {environment: {API_HTTP_PORT: '3000'}}}"}
	if _, err := target.verifyRollbackRoute(t.Context(), nil, ""); err != nil {
		t.Fatal(err)
	}
	target.Domain = "shop.example.com"
	const docker = `#!/bin/sh
case "$*" in
"exec forj-ingress ingress list")
  if [ "$ROUTE" = error ]; then exit 1; fi
  echo "$ROUTE";;
"ps -q --no-trunc --filter name=^/shop-handoff$ "*) ;;
"ps -a "*)
 if [ "$OWNER" = v1 ]; then echo 'running forj-proxy v1'; fi;;
"exec forj-proxy "*) printf 'shop.example.com {\n reverse_proxy shop-web:3000 {\n';;
*) exit 2;;
esac`
	if err := os.WriteFile("docker", []byte(docker), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ route, owner, want string }{
		{`[{"project":"shop","domain":"shop.example.com","upstream":"shop-web:3000"}]`, "", ""},
		{`[{"project":"shop","domain":"shop.example.com","upstream":"shop-handoff:3000"}]`, "", "run forj deploy"},
		{"[]", "", "run forj deploy"},
		{"error", "v1", ""},
		{"error", "", "cannot verify"},
	} {
		t.Setenv("ROUTE", tc.route)
		t.Setenv("OWNER", tc.owner)
		_, err := target.verifyRollbackRoute(t.Context(), nil, "")
		if (err != nil) != (tc.want != "") || err != nil && !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("route %s, owner %q: %v", tc.route, tc.owner, err)
		}
	}
	target.Manifest = "services: {}"
	t.Setenv("ROUTE", `[{"project":"shop","domain":"shop.example.com","upstream":"shop-web:3000"}]`)
	if _, err := target.verifyRollbackRoute(t.Context(), nil, ""); err == nil || !strings.Contains(err.Error(), "valid App port") {
		t.Fatalf("accepted missing rollback listener: %v", err)
	}
}

// TestPendingRollback requires the saved build, live port and unique running container to agree.
func TestPendingRollback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("PATH", root)
	const docker = `#!/bin/sh
case "$*" in
"exec forj-ingress ingress list") echo '[{"project":"shop","domain":"shop.test","upstream":"shop-handoff:3000"}]';;
"ps -q --no-trunc --filter name=^/shop-handoff$ --filter label=dev.goforj.handoff=shop --filter label=dev.goforj.rollback="*)
  if [ "$RESULT" = error ]; then exit 1; fi
  if [ "$9" = "label=$SAVED_LABEL" ]; then echo "$RESULT"; fi;;
*) exit 2;;
esac`
	if err := os.WriteFile("docker", []byte(docker), 0700); err != nil {
		t.Fatal(err)
	}
	r := deploymentRelease{Project: "shop", Domain: "shop.test", Manifest: deploymentHeader + "services: {app: {environment: {API_HTTP_PORT: '3000'}}}"}
	id := strings.Repeat("a", 64)
	other := r
	other.Manifest += "\n# other build"
	redeployed := r
	redeployed.DeployedAt = "2026-12-26T03:46:30Z"
	for _, tc := range []struct{ name, label, result, wantID, wantErr string }{
		{"matching", r.rollbackLabel(), id, id, ""},
		{"forward deploy", "", id, "", "reconcile the route"},
		{"different release", other.rollbackLabel(), id, "", "reconcile the route"},
		{"different deployment of the same build", redeployed.rollbackLabel(), id, "", "reconcile the route"},
		{"missing or stopped", r.rollbackLabel(), "", "", "reconcile the route"},
		{"lookup failed", r.rollbackLabel(), "error", "", "check the temporary rollback App"},
		{"ambiguous", r.rollbackLabel(), id + "\n" + id, "", "expected one rollback container"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("SAVED_LABEL", tc.label)
			t.Setenv("RESULT", tc.result)
			got, err := r.verifyRollbackRoute(t.Context(), nil, "")
			if got.candidate != tc.wantID || got.promoted || (err != nil) != (tc.wantErr != "") || err != nil && !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("rollback container %+v, error %v", got, err)
			}
		})
	}
	t.Setenv("RESULT", "error")
	if got, err := r.pendingRollback(t.Context(), nil, "shop-handoff:4000", ""); got.candidate != "" || err != nil {
		t.Fatalf("unexpected port accepted: %+v, %v", got, err)
	}
	r.Migrates = true
	if got, err := r.pendingRollback(t.Context(), nil, "shop-handoff:3000", ""); got.candidate != "" || err != nil {
		t.Fatalf("migration release accepted: %+v, %v", got, err)
	}
}

// TestPendingRollbackDNSIdentity keeps interrupted switches discoverable after shortening the temporary DNS label.
func TestPendingRollbackDNSIdentity(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("PATH", root)
	const docker = `#!/bin/sh
case "$*" in
"exec forj-ingress ingress list")
 printf '[{"project":"%s","domain":"shop.test","upstream":"%s"}]' "$PROJECT" "$UPSTREAM";;
"ps -q --no-trunc --filter name=^/$HANDOFF$ --filter label=dev.goforj.handoff=$PROJECT --filter label=$LABEL"|\
"ps -aq --no-trunc --filter name=^/$HANDOFF$ --filter label=dev.goforj.handoff=$PROJECT --filter label=$LABEL") echo "$ID";;
*) exit 2;;
esac`
	if err := os.WriteFile("docker", []byte(docker), 0700); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("a", 64)
	t.Setenv("ID", id)
	for _, size := range []int{55, 56, 59, 60, 128} {
		release := deploymentRelease{Project: strings.Repeat("x", size), Domain: "shop.test", ID: id, Manifest: deploymentHeader + "services: {app: {environment: {API_HTTP_PORT: '3000'}}}"}
		stack := release.rollbackStack()
		if stack == nil {
			t.Fatalf("lost rollback for %d characters", size)
		}
		name, _ := stack.handoffIdentity()
		t.Setenv("PROJECT", release.Project)
		t.Setenv("HANDOFF", name)
		t.Setenv("LABEL", release.rollbackLabel())
		for _, promoted := range []bool{false, true} {
			upstream, liveID := name+":3000", ""
			if promoted {
				upstream, liveID = webAlias(release.Project)+":3000", id
			}
			t.Setenv("UPSTREAM", upstream)
			pending, err := release.verifyRollbackRoute(t.Context(), nil, liveID)
			if err != nil || pending.candidate != id || pending.promoted != promoted {
				t.Fatalf("lost rollback identity for %d characters (promoted %t): %+v, %v", size, promoted, pending, err)
			}
		}
	}
}

// TestRollbackFinalDrain requires both the live build and the temporary container before resuming cleanup.
func TestRollbackFinalDrain(t *testing.T) {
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
case "$*" in
"exec forj-ingress ingress list") echo '[{"project":"shop","domain":"shop.test","upstream":"shop-web:3000"}]';;
"ps -aq --no-trunc --filter name=^/shop-handoff$ --filter label=dev.goforj.handoff=shop --filter label=dev.goforj.rollback="*)
  if [ "$9" = "label=$SAVED_LABEL" ]; then echo "$CANDIDATE"; fi;;
"container inspect "*" forj-ingress") echo go-v1;;
"exec forj-ingress ingress drain --domain shop.test") test "$MODE" = finished || exit 1;;
"ps -a "*) printf '{"service":"app","state":"running","status":"Up (healthy)","build":"%s"}\n' "$BUILD";;
"container inspect "*" $CANDIDATE") echo 65;;
"stop $CANDIDATE"|"rm $CANDIDATE") echo "$1" >>retired;;
*) echo "$*" >>unexpected;exit 1;;
esac`
	if err := os.WriteFile("docker", []byte(docker), 0700); err != nil {
		t.Fatal(err)
	}
	build := strings.Repeat("a", 64)
	t.Setenv("BUILD", build)
	previous := deploymentRelease{ID: buildSetID(map[string]string{"app": build}), Apps: []string{"app"}, Project: "shop", Domain: "shop.test", Manifest: deploymentHeader + "services: {app: {environment: {API_HTTP_PORT: '3000'}}}"}
	h := deploymentHistory{Active: deploymentRelease{ID: strings.Repeat("b", 64)}, Previous: previous}
	candidate := strings.Repeat("c", 64)
	t.Setenv("CANDIDATE", candidate)
	commits := 0
	commit := func(context.Context) error { commits++; return nil }
	for _, tc := range []struct {
		id, label string
		promoted  bool
	}{
		{previous.ID, "another rollback", false},
		{h.Active.ID, previous.rollbackLabel(), false},
		{"", previous.rollbackLabel(), false},
		{previous.ID, previous.rollbackLabel(), true},
	} {
		t.Setenv("SAVED_LABEL", tc.label)
		pending, err := previous.verifyRollbackRoute(t.Context(), nil, tc.id)
		if err != nil || pending.promoted != tc.promoted || (pending.candidate == candidate) != tc.promoted {
			t.Fatalf("unexpected switch %+v: %v", pending, err)
		}
		if !tc.promoted {
			continue
		}
		if err := h.rollback(t.Context(), "", nil, pending, commit); err == nil || !strings.Contains(err.Error(), "shop-web") {
			t.Fatalf("missing retry: %v", err)
		}
		if commits != 0 {
			t.Fatal("committed before drain completed")
		}
		if _, err := os.Stat("retired"); !os.IsNotExist(err) {
			t.Fatal("retired before drain")
		}
		t.Setenv("MODE", "finished")
		if err := h.rollback(t.Context(), "", nil, pending, commit); err != nil {
			t.Fatal(err)
		}
		if commits != 1 {
			t.Fatalf("commit count = %d, want 1", commits)
		}
		if got, err := os.ReadFile("retired"); err != nil || string(got) != "stop\nrm\n" {
			t.Fatal(string(got), err)
		}
		if got, err := os.ReadFile(deploymentDir + "/compose.yaml"); err != nil || string(got) != previous.Manifest {
			t.Fatal("missing restored manifest", err)
		}
		if _, err := os.Stat("unexpected"); !os.IsNotExist(err) {
			t.Fatal("restarted an already restored service")
		}
	}
}

// TestRollbackRetryKeepsActiveBundle protects the old release while requests are still draining.
func TestRollbackRetryKeepsActiveBundle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("PATH", root)
	const docker = `#!/bin/sh
case "$*" in
"container inspect "*" forj-ingress") echo "$OWNER";;
"exec forj-ingress ingress drain --domain shop.test") echo "active native requests" >&2; exit 1;;
"exec forj-ingress sh "*) echo "active nginx requests" >&2; exit 1;;
*) echo "unexpected $*" >&2; exit 2;;
esac`
	if err := os.WriteFile("docker", []byte(docker), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	h := deploymentHistory{
		Active:   deploymentRelease{Manifest: deploymentHeader + "active"},
		Previous: deploymentRelease{Project: "shop", Domain: "shop.test", Manifest: deploymentHeader + "services: {app: {environment: {API_HTTP_PORT: '3000'}}}"},
	}
	if err := h.Active.writeDescriptors(); err != nil {
		t.Fatal(err)
	}
	committed := false
	commit := func(context.Context) error { committed = true; return nil }
	for _, tc := range []struct{ owner, want string }{
		{"go-v1", "active native requests"},
		{"nginx-v1", "active nginx requests"},
		{"unknown", "cannot verify managed ingress"},
	} {
		t.Setenv("OWNER", tc.owner)
		err := h.rollback(t.Context(), "", nil, rollbackSwitch{candidate: strings.Repeat("a", 64)}, commit)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("owner %q: %v", tc.owner, err)
		}
		if committed {
			t.Fatal("committed before active requests drained")
		}
		if got, err := os.ReadFile(deploymentDir + "/compose.yaml"); err != nil || string(got) != h.Active.Manifest {
			t.Fatalf("active bundle changed: %s (%v)", got, err)
		}
	}
}

// TestRollbackStoppedProof keeps recovery restricted to the saved promotion and running serving candidates.
func TestRollbackStoppedProof(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("PATH", root)
	const docker = `#!/bin/sh
case "$*" in
"ps -q --no-trunc "*)
  test "$STATE" = running || exit 0;;
"ps -aq --no-trunc "*) :;;
*) exit 2;;
esac
if [ "$STATE" = missing ]; then exit 0; fi
if [ "$STATE" = failed ]; then exit 1; fi
if [ "$9" = "label=$LABEL" ]; then echo "$CANDIDATE"; fi
`
	if err := os.WriteFile("docker", []byte(docker), 0700); err != nil {
		t.Fatal(err)
	}
	previous := deploymentRelease{ID: strings.Repeat("a", 64), Project: "shop", Domain: "shop.test", Manifest: deploymentHeader + "services: {app: {environment: {API_HTTP_PORT: '3000'}}}"}
	h := deploymentHistory{Active: deploymentRelease{ID: strings.Repeat("b", 64)}, Previous: previous}
	candidate := strings.Repeat("c", 64)
	for _, tc := range []struct {
		name, upstream, live, state, label, candidate string
		want, promoted, failure                       bool
	}{
		{"serving", "shop-handoff:3000", h.Active.ID, "running", previous.rollbackLabel(), candidate, true, false, false},
		{"stopped serving", "shop-handoff:3000", h.Active.ID, "stopped", previous.rollbackLabel(), candidate, false, false, false},
		{"stopped promoted", "shop-web:3000", previous.ID, "stopped", previous.rollbackLabel(), candidate, true, true, false},
		{"running promoted", "shop-web:3000", previous.ID, "running", previous.rollbackLabel(), candidate, true, true, false},
		{"missing proof", "shop-web:3000", previous.ID, "missing", previous.rollbackLabel(), candidate, false, false, false},
		{"wrong build", "shop-web:3000", h.Active.ID, "stopped", previous.rollbackLabel(), candidate, false, false, false},
		{"unknown build", "shop-web:3000", "", "stopped", previous.rollbackLabel(), candidate, false, false, false},
		{"wrong main port", "shop-web:4000", previous.ID, "stopped", previous.rollbackLabel(), candidate, false, false, false},
		{"wrong temporary port", "shop-handoff:4000", previous.ID, "running", previous.rollbackLabel(), candidate, false, false, false},
		{"wrong owner", "shop-web:3000", previous.ID, "stopped", "dev.goforj.rollback=other", candidate, false, false, false},
		{"lookup failure", "shop-web:3000", previous.ID, "failed", previous.rollbackLabel(), candidate, false, false, true},
		{"ambiguous", "shop-web:3000", previous.ID, "stopped", previous.rollbackLabel(), candidate + "\n" + candidate, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("STATE", tc.state)
			t.Setenv("LABEL", tc.label)
			t.Setenv("CANDIDATE", tc.candidate)
			pending, err := previous.pendingRollback(t.Context(), nil, tc.upstream, tc.live)
			if (err != nil) != tc.failure || (pending.candidate != "") != tc.want || pending.promoted != tc.promoted {
				t.Fatalf("switch %+v: %v", pending, err)
			}
			if tc.live == previous.ID && err == nil {
				if err := h.verifyLiveRollback(tc.live, "", pending.candidate != "", nil); (err == nil) != tc.want {
					t.Fatalf("stale checkout protection: %v", err)
				}
			}
		})
	}
}

// TestRollbackRecordsBeforeRemoval preserves durable proof through failed history writes and reports completed cleanup failures.
func TestRollbackRecordsBeforeRemoval(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	for _, failure := range []string{"", "history", "remove", "prior-removal", "inspect", "changed", "exited", "unhealthy", "starting"} {
		t.Run(failure, func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			t.Setenv("PATH", root)
			t.Setenv("FAIL", failure)
			if err := os.MkdirAll(deploymentDir, 0700); err != nil {
				t.Fatal(err)
			}
			const docker = `#!/bin/sh
case "$*" in
"exec forj-ingress ingress list") echo '[{"project":"shop","domain":"shop.test","upstream":"shop-web:3000"}]';;
"ps -aq --no-trunc "*)
  test -f exists && echo "$CANDIDATE";;
"ps -q --no-trunc "*)
  test ! -f stopped && echo "$CANDIDATE";;
"container inspect "*" forj-ingress") echo go-v1;;
"exec forj-ingress ingress drain --domain shop.test") : > drained;;
"ps -a "*)
  test -f drained || exit 2
  state=running health=healthy
  case "$FAIL" in
    inspect) exit 1;;
    changed) BUILD=$CANDIDATE;;
    exited) state=exited;;
    unhealthy) health=unhealthy;;
    starting) health='health: starting';;
  esac
  printf '{"service":"app","state":"%s","status":"Up (%s)","build":"%s"}\n' "$state" "$health" "$BUILD";;
"compose -p shop -f compose.yaml up --detach --wait --no-build --no-recreate --pull never")
  : > ../../waited
  test "$FAIL" != unhealthy;;
"container inspect "*" $CANDIDATE") echo 65;;
"stop $CANDIDATE") : > stopped;;
"rm $CANDIDATE")
  test -f stopped || exit 3
  test "$FAIL" = prior-removal || test -f committed || exit 4
  : > removed
  test "$FAIL" != remove && test "$FAIL" != prior-removal || exit 1
  /bin/rm exists;;
*) echo "$*" >> unexpected; exit 2;;
esac`
			if err := os.WriteFile("docker", []byte(docker), 0700); err != nil {
				t.Fatal(err)
			}
			candidate := strings.Repeat("c", 64)
			t.Setenv("CANDIDATE", candidate)
			build := strings.Repeat("a", 64)
			previous := deploymentRelease{ID: buildSetID(map[string]string{"app": build}), Apps: []string{"app"}, Project: "shop", Domain: "shop.test", Manifest: deploymentHeader + "services: {app: {environment: {API_HTTP_PORT: '3000'}}}"}
			t.Setenv("BUILD", build)
			h := deploymentHistory{Active: deploymentRelease{ID: strings.Repeat("b", 64), Project: "shop", Manifest: deploymentHeader + "active"}, Previous: previous}
			if err := os.WriteFile("exists", nil, 0600); err != nil {
				t.Fatal(err)
			}
			record := hostRecord{History: h, Pending: &pendingRelease{Release: previous, Rollback: true}}
			commits := 0
			commit := func(context.Context) error {
				commits++
				if os.Getenv("FAIL") == "history" {
					return fmt.Errorf("host history write failed; retry forj deploy:rollback")
				}
				if _, err := os.Stat("stopped"); err != nil {
					t.Fatalf("committed before stopping the temporary App: %v", err)
				}
				if _, err := os.Stat("removed"); err == nil && failure != "prior-removal" {
					t.Fatal("removed proof before committing")
				}
				record.promote()
				return os.WriteFile("committed", nil, 0600)
			}
			if failure == "prior-removal" {
				// Reproduce an interrupted retirement that stopped the candidate but left its proof.
				if err := retireHandoff(t.Context(), nil, candidate); err == nil {
					t.Fatal("expected interrupted retirement")
				}
				t.Setenv("FAIL", "")
				pending, err := previous.verifyRollbackRoute(t.Context(), nil, previous.ID)
				if err != nil || pending.candidate != candidate || !pending.promoted {
					t.Fatalf("cannot resume stopped candidate: %+v, %v", pending, err)
				}
				if err := h.verifyLiveRollback(previous.ID, "", true, nil); err != nil {
					t.Fatal(err)
				}
			}
			err := h.rollback(t.Context(), "", nil, rollbackSwitch{candidate: candidate, promoted: true}, commit)
			wantWait := failure == "unhealthy" || failure == "starting" || failure == "exited"
			if _, waitErr := os.Stat("waited"); (waitErr == nil) != wantWait {
				t.Fatalf("wait for Compose readiness: %v, rollback: %v", waitErr, err)
			}
			if (err != nil) != (failure != "" && failure != "prior-removal" && failure != "exited" && failure != "starting") {
				t.Fatalf("record rollback: %v", err)
			}
			switch failure {
			case "inspect", "changed", "unhealthy":
				for _, path := range []string{"stopped", "removed", "committed"} {
					if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
						t.Fatalf("premature rollback cleanup at %s: %v", path, statErr)
					}
				}
				if commits != 0 {
					t.Fatal("committed an unverified rollback")
				}
				if failure == "unhealthy" && !strings.Contains(err.Error(), "retry forj deploy:rollback") {
					t.Fatalf("missing recovery step: %v", err)
				}
				return
			case "history":
				if _, err := os.Stat("removed"); !os.IsNotExist(err) {
					t.Fatal("removed proof before recording history")
				}
				if !strings.Contains(err.Error(), "retry forj deploy:rollback") {
					t.Fatal(err)
				}
				if commits != 1 || record.Pending == nil || record.History.Active.ID != h.Active.ID {
					t.Fatal("failed host commit consumed recovery state")
				}
				t.Setenv("FAIL", "")
				pending, err := previous.verifyRollbackRoute(t.Context(), nil, previous.ID)
				if err != nil || !pending.promoted || pending.candidate != candidate {
					t.Fatalf("lost stopped proof: %+v, %v", pending, err)
				}
				if err := h.verifyLiveRollback(previous.ID, "", true, nil); err != nil {
					t.Fatal(err)
				}
				if err := h.rollback(t.Context(), "", nil, pending, commit); err != nil {
					t.Fatal(err)
				}
			case "remove":
				for _, want := range []string{"rollback is complete and recorded", "docker rm " + candidate, "Do not retry forj deploy:rollback"} {
					if !strings.Contains(err.Error(), want) {
						t.Fatalf("missing %q: %v", want, err)
					}
				}
			}
			got := record.History
			wantCommits := 1
			if failure == "history" {
				wantCommits = 2
			}
			if commits != wantCommits || record.Pending != nil || got.Active.ID != previous.ID || got.Previous.ID != h.Active.ID {
				t.Fatalf("incorrect promoted history after %d commits: %+v", commits, got)
			}
			if _, err := os.Stat("unexpected"); !os.IsNotExist(err) {
				t.Fatal("unexpected deployment command")
			}
		})
	}
}

// TestPromotedRollbackWithoutBuildDownload finishes retirement without requiring saved binaries again.
func TestPromotedRollbackWithoutBuildDownload(t *testing.T) {
	h := fakeHost(t, `"ps -a")
 printf '{"service":"app","state":"running","status":"Up (healthy)","build":"%s"}\n' "$RESTORED_BUILD";;
"ps -aq") echo "$CANDIDATE";;
"exec forj-ingress")
 case "$4" in
 list) echo '[{"project":"shop-production","domain":"shop.test","upstream":"shop-production-web:3000"}]';;
 drain) :;;
 *) exit 64;;
 esac;;
"container inspect") case "$*" in *StopTimeout*) echo 65;; *) echo go-v1;; esac;;
"stop "*|"rm "*) :;;
`)
	active := h.record.History.Active
	active.Domain, active.Ingress = "shop.test", "managed"
	active.Manifest = strings.Replace(active.Manifest, "  app:\n", "  app:\n    environment: {API_HTTP_PORT: '3000'}\n", 1)
	previous := active
	build := strings.Repeat("c", 64)
	previous.ID = buildSetID(map[string]string{"app": build})
	previous.Manifest = strings.ReplaceAll(active.Manifest, strings.Repeat("a", 64), build)
	h.record.History = deploymentHistory{Active: active, Previous: previous}
	h.record.Pending = &pendingRelease{Release: previous, Rollback: true, Environment: h.record.Environment}
	t.Setenv("RESTORED_BUILD", build)
	t.Setenv("CANDIDATE", strings.Repeat("d", 64))
	writeFakeHost(t, h)
	data, err := os.ReadFile("docker")
	if err != nil {
		t.Fatal(err)
	}
	data = []byte(strings.Replace(string(data), `*'dd iflag=fullblock'*) while IFS= read -r digest; do printf '%s 3\napp' "$digest"; done`, `*'dd iflag=fullblock'*) exit 93`, 1))
	if err := os.WriteFile("docker", data, 0700); err != nil {
		t.Fatal(err)
	}
	if err := (&RollbackCmd{Target: h.name, NoInteraction: true}).Run(t.Context()); err != nil {
		t.Fatalf("promoted rollback still required saved binaries: %v", err)
	}
	log, err := os.ReadFile("docker.log")
	if err != nil || strings.Contains(string(log), "dd iflag=fullblock if=") || strings.Contains(string(log), "compose ") || !strings.Contains(string(log), "stop ") || !strings.Contains(string(log), "rm "+strings.Repeat("d", 64)) {
		t.Fatalf("rollback did not retire existing candidate without downloads or builds: %v, %s", err, log)
	}
	_, saved, err := openDeployment(t.Context(), h.name)
	if err != nil || saved.record.Pending != nil || saved.record.History.Active.ID != previous.ID {
		t.Fatalf("promoted rollback was not recorded: %v", err)
	}
}
