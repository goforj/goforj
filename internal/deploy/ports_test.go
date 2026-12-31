package deploy

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"goforj.dev/internal/commandtest"
	"goforj.dev/internal/compose"
	"goforj.dev/internal/deploy/targets"
	"gopkg.in/yaml.v3"
)

// TestDeploymentListeners covers both explicit protocol selection and Docker's conventional TCP default.
func TestDeploymentListeners(t *testing.T) {
	apps := []string{"app", "game", "localhost"}
	want := deploymentListeners{"tcp:5000": "app:5000", "tcp:9000": "app:7000", "udp:9000": "game:7000", "udp:443": "app:65535"}
	listeners, err := parseDeploymentListeners([]string{"9000:game:7000/udp", "9000:7000", "5000", "443:65535/udp"}, apps)
	if err != nil || !maps.Equal(listeners, want) {
		t.Fatalf("listeners %v: %v", listeners, err)
	}
	again, err := parseDeploymentListeners(strings.Split(listeners.spec(), ","), apps)
	if err != nil || !maps.Equal(again, want) || again.spec() != listeners.spec() {
		t.Fatalf("persisted %q: %v", listeners.spec(), err)
	}
	for _, tc := range []struct {
		specs []string
		want  string
	}{
		{nil, ""}, {[]string{"none"}, ""},
		{[]string{"9000", "9000:game:7000/tcp"}, "duplicate"},
		{[]string{"none", "9000"}, "by itself"},
		{[]string{"80:7000"}, "reserved"}, {[]string{"443"}, "reserved"}, {[]string{"18081/tcp"}, "reserved"},
		{[]string{"1:database_app:5432"}, "Project App"}, {[]string{"1:localhost:2"}, "Project App"},
	} {
		got, err := parseDeploymentListeners(tc.specs, apps)
		if len(got) != 0 || (err == nil) != (tc.want == "") || err != nil && !strings.Contains(err.Error(), tc.want) {
			t.Errorf("specs %q: %v, %v", tc.specs, got, err)
		}
	}
	for _, invalid := range []string{"", " 1", "+2", "01", "0", "1:0", "1:", "1:65536", "65536", "7000:game:01", "9000:app:7000:12", "9000/", "9000/http", "7000/tcp/udp", "9000-9005"} {
		if _, err := parseDeploymentListeners([]string{invalid}, apps); err == nil {
			t.Errorf("accepted %q", invalid)
		}
	}
}

// TestDeploymentListenerDNSBoundary catches unresolvable App names for both transports before building.
func TestDeploymentListenerDNSBoundary(t *testing.T) {
	for _, size := range []int{63, 64} {
		app := strings.Repeat("x", size)
		for _, protocol := range []string{"tcp", "udp"} {
			stack := newDeploymentStack("shop")
			stack.Apps[app] = map[string]string{"service": app}
			stack.Services[app] = map[string]any{}
			err := stack.publishPorts([]string{"9000:" + app + ":7000/" + protocol})
			if size == 63 {
				if err != nil || stack.Listeners[protocol+":9000"] != app+":7000" {
					t.Fatalf("valid %s App rejected: %v, %v", protocol, stack.Listeners, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "--publish App") || !strings.Contains(err.Error(), "63-character DNS label") {
				t.Fatalf("missing %s DNS validation: %v", protocol, err)
			}
		}
	}
}

// TestDeploymentLongSavedListenerStatus keeps a previously accepted route visible until the operator withdraws it.
func TestDeploymentLongSavedListenerStatus(t *testing.T) {
	h := liveHostFixture(t)
	app := strings.Repeat("x", 64)
	r := &h.record.History.Active
	r.Apps = append(r.Apps, app)
	r.Publish = "9000:" + app + ":7000/udp"
	for image := range h.record.Artifacts {
		r.Manifest += "  " + app + ":\n    build: ./" + image + "\n  forj-ports:\n    build: ./" + image + "\n"
	}
	writeFakeHost(t, h)
	out, _, err := captureUseOutput(t, func() error { return (&StatusCmd{JSON: true}).Run(t.Context()) })
	if err != nil {
		t.Fatal(err)
	}
	var report deploymentStatus
	if err := json.Unmarshal([]byte(out), &report); err != nil || report.Listeners["udp:9000"] != app+":7000" {
		t.Fatalf("missing saved listener in status: %s, %v", out, err)
	}
}

// TestDeploymentLongSavedListenerWithdrawal lets operators clear an old unresolvable mapping without editing shared configuration.
func TestDeploymentLongSavedListenerWithdrawal(t *testing.T) {
	writePreviewFixture(t, "cli, web_api")
	app := strings.Repeat("x", 64)
	config, err := os.ReadFile(".goforj.yml")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(".goforj.yml", []byte(strings.Replace(string(config), "invoices", app, 1)), 0600); err != nil {
		t.Fatal(err)
	}
	shared := "targets:\n  production:\n    context: fixture\n    publish: ['9000:" + app + ":7000/udp']\n"
	if err := os.WriteFile("deploy.yaml", []byte(shared), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := targets.Load(); err != nil {
		t.Fatalf("old mapping prevented inspection: %v", err)
	}
	err = commandtest.Execute(t.Context(), []string{"deploy", "--dry-run", "--target", "production"}, &Cmd{})
	if err == nil || !strings.Contains(err.Error(), "63-character DNS label") {
		t.Fatalf("old mapping could be deployed: %v", err)
	}
	for _, publish := range []string{"none", "9000:7000/udp"} {
		if err := commandtest.Execute(t.Context(), []string{"deploy", "--dry-run", "--target", "production", "--publish", publish}, &Cmd{}); err != nil {
			t.Fatalf("old mapping prevented replacement with %q: %v", publish, err)
		}
	}
}

// TestDeploymentPublishPreview exercises the public CLI without a Docker client, resolver or build tool.
func TestDeploymentPublishPreview(t *testing.T) {
	writePreviewFixture(t, "cli, web_api")
	raw := deploymentPreviewOutput(t, "--json", "--domain", "shop.example.com", "--publish", "9000:7000", "--publish", "9000:invoices:7000/udp")
	var report deploymentPreview
	if err := json.Unmarshal([]byte(raw), &report); err != nil || !maps.Equal(report.Listeners, deploymentListeners{"tcp:9000": "app:7000", "udp:9000": "invoices:7000"}) || report.Domain != "shop.example.com" {
		t.Fatalf("unexpected preview %s: %v", raw, err)
	}
	human := deploymentPreviewOutput(t, "--publish=9000:7000,9000:invoices:7000/udp")
	for _, want := range []string{"9000 -> app:7000", "9000 -> invoices:7000", "all IPv4 interfaces", "UDP", "TCP"} {
		if !strings.Contains(human, want) {
			t.Errorf("missing %s in %s", want, human)
		}
	}
	if out := deploymentPreviewOutput(t, "--publish", "none"); !strings.Contains(out, "Remove this Project's") {
		t.Fatal(out)
	}
	if out := deploymentPreviewOutput(t, "--publish", "none", "--json"); !strings.Contains(out, `"withdraw_listeners":true`) {
		t.Fatal(out)
	}
	if _, err := os.Stat("deploy"); !os.IsNotExist(err) {
		t.Fatalf("preview wrote to checkout: %v", err)
	}
	for _, args := range [][]string{{"deploy", "--dry-run"}, {"deploy:render"}} {
		err := commandtest.Execute(t.Context(), append(args, "--publish", "5000:typo:6000/udp"), &Cmd{}, &RenderCmd{})
		if err == nil || !strings.Contains(err.Error(), "typo") {
			t.Errorf("%v: %v", args, err)
		}
	}
}

// TestDeploymentPortBundle checks the pinned module independently of the workstation's actual Go cache.
func TestDeploymentPortBundle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Go fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	t.Setenv("GOFLAGS", "-broken")
	t.Setenv("GOWORK", "project.work")
	t.Setenv("SOURCE", dir)
	t.Setenv("MODULE", nativeIngress.path+"@"+nativeIngress.version)
	t.Setenv("SUM", nativeIngress.sum)
	t.Setenv("MODSUM", nativeIngress.modSum)
	const tool = `#!/bin/sh
test "$GOWORK" = off && test -z "$GOFLAGS" || exit 2
if test "$*" = "mod download -json $MODULE"; then
 case "$MODE" in
  missing) echo '{"Error":"module unavailable"}'; exit 1;;
  invalid) echo 'not JSON'; exit 1;;
  badmod) MODSUM=wrong;;
  badsum) SUM=wrong;;
  nodir) SOURCE="";;
 esac
 echo "{\"Dir\":\"$SOURCE\",\"Sum\":\"$SUM\",\"GoModSum\":\"$MODSUM\"}"
 exit 0
fi
test "$1" = build && test "$GOOS/$GOARCH" = linux/arm64 && test "$CGO_ENABLED" = 0 || exit 3
test "$MODE" = build && exit 4
while test "$1" != -o; do shift; done
echo binary >"$2"
`
	if err := os.WriteFile("go", []byte(tool), 0700); err != nil {
		t.Fatal(err)
	}
	for mode, want := range map[string]string{"missing": "module unavailable", "invalid": "cannot download", "badmod": "checksum", "badsum": "checksum", "nodir": "checksum", "build": "build GoForj Ingress"} {
		t.Setenv("MODE", mode)
		if _, err := packagePortProxy(t.Context(), dir, "arm64"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: expected %q, got %v", mode, want, err)
		}
	}
	t.Setenv("MODE", "")
	image, err := packagePortProxy(t.Context(), dir, "arm64")
	if err != nil {
		t.Fatal(err)
	}
	again, err := packagePortProxy(t.Context(), dir, "arm64")
	if err != nil || again != image {
		t.Fatalf("repeat build %q: %v", again, err)
	}
	data, err := os.ReadFile(filepath.Join(image, "Dockerfile"))
	if err != nil || !bytes.Contains(data, []byte("FROM scratch")) || !bytes.Contains(data, []byte("COPY --chmod=0555 app /ingress")) || !bytes.Contains(data, []byte("USER 65532:65532")) || !bytes.Contains(data, []byte("HEALTHCHECK")) {
		t.Fatalf("image runtime %s: %v", data, err)
	}
	if pending, err := filepath.Glob(".build-*"); err != nil || len(pending) > 0 {
		t.Fatalf("leaked staging dirs %v: %v", pending, err)
	}
}

// TestDeploymentPortBinding keeps runtime exposure pinned to the host record after a checkout changes.
func TestDeploymentPortBinding(t *testing.T) {
	h := &hostDeployment{destination: destination{project: "shop-production", shared: targets.Target{Host: "ops@host"}}, record: hostRecord{History: deploymentHistory{Active: deploymentRelease{Project: "shop-production", Domain: "shop.example.com", Publish: "9000:app:7000/tcp"}}}}
	target := h.pinnedTarget()
	if target.Publish != "9000:app:7000/tcp" || target.Domain != "shop.example.com" || target.Host != "ops@host" {
		t.Fatalf("host routing lost: %+v", target)
	}
	h.record.Withdrawn = true
	target = h.pinnedTarget()
	if target.Domain != "" || target.Publish != "9000:app:7000/tcp" {
		t.Fatalf("HTTPS withdrawal changed transport listeners: %+v", target)
	}
}

// TestDeploymentPrivateStart checks live publication before restoring a private release from host state.
func TestDeploymentPrivateStart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	const docker = `"ps --no-trunc") ;;
"ps -aq") test "$PROXY" != unavailable || exit 4; echo "$PROXY" ;;
"ps -a") case "$*" in *name=*) echo "$ROUTE" ;; esac ;;
"exec forj-ingress") echo '[{"project":"shop-production","domain":"shop.test","upstream":"shop-production-web:3000"}]' ;;
`
	h := fakeHost(t, docker)
	for _, tc := range []struct{ proxy, route, want string }{
		{"unavailable", "", "proxy ps"},
		{"running", "", "forj deploy --target production"},
		{"", "running forj-ingress go-v1", "forj deploy:unroute --target production"},
	} {
		t.Setenv("PROXY", tc.proxy)
		t.Setenv("ROUTE", tc.route)
		_, err := h.runtime(t.Context(), h.managedCommand([]string{"up"}, true, true), &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("private start: want %q, got %v", tc.want, err)
		}
	}
	raw, err := os.ReadFile("docker.log")
	if err != nil || strings.Contains(string(raw), "compose --project-name") {
		t.Fatalf("private start reached Compose: %s, %v", raw, err)
	}
	t.Setenv("PROXY", "")
	t.Setenv("ROUTE", "")
	if _, err := h.runtime(t.Context(), h.managedCommand([]string{"up"}, true, true), &bytes.Buffer{}); err != nil {
		t.Fatalf("private host without publication cannot restart: %v", err)
	}
	if raw, err := os.ReadFile("changes"); err != nil || !strings.Contains(string(raw), " up") {
		t.Fatalf("private restart did not reach Compose: %s, %v", raw, err)
	}
}

// TestDeploymentControllerPortCheck confines the redundant probe exemption to the immediate child.
func TestDeploymentControllerPortCheck(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	binding := compose.Binding{Project: "shop", Files: []string{"missing"}}
	d := selectedDeployment{composeDeployment: composeDeployment{Binding: binding}, args: []string{"deploy"}}
	started := false
	activate := func() error { started = true; return nil }
	t.Setenv(deploymentParent, strconv.Itoa(os.Getppid()))
	if err := d.startBundle(t.Context(), activate); err != nil || !started {
		t.Fatalf("controller could not start its child: %v", err)
	}
	started = false
	d.withdrawPorts = true
	if err := d.startBundle(t.Context(), activate); err == nil || started {
		t.Fatalf("unexpected explicit withdrawal: %v", err)
	}
	t.Setenv(deploymentParent, strconv.Itoa(os.Getpid()))
	d.withdrawPorts = false
	if err := d.startBundle(t.Context(), activate); err == nil || started {
		t.Fatalf("stale marker bypassed verification: %v", err)
	}
}

// TestDeploymentPortService checks that transport traffic cannot reach an unselected App or database network.
func TestDeploymentPortService(t *testing.T) {
	writePreviewFixture(t, "cli, web_api, database_sqlite")
	p, err := planDeployment()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.route("shop.example.com"); err != nil {
		t.Fatal(err)
	}
	if err := p.publishPorts([]string{"9000:7000/udp", "9000:7000"}); err != nil {
		t.Fatal(err)
	}
	spec := p.Services[portProxyService]
	if !slices.Equal(spec["ports"].([]string), []string{"0.0.0.0:9000:9000/tcp", "0.0.0.0:9000:9000/udp"}) ||
		!slices.Equal(spec["networks"].([]string), []string{"ports"}) || spec["volumes"] != nil || spec["env_file"] != nil ||
		spec["depends_on"].(map[string]map[string]string)["app"]["condition"] != "service_healthy" {
		t.Fatalf("proxy service: %+v", spec)
	}
	command := spec["command"].([]string)
	if !slices.Equal(command, []string{"serve", "--project", p.Name, "--listeners", `{"tcp:9000":"app:7000","udp:9000":"app:7000"}`}) {
		t.Fatalf("unexpected argv %v", command)
	}
	if p.Services["invoices"]["networks"] != nil || p.Services["migrate_app"]["networks"] != nil || len(p.Services["app"]["networks"].(map[string]any)) != 3 {
		t.Fatalf("unexpected network membership: %+v", p.Services)
	}
	if _, err := yaml.Marshal(p.deploymentStack); err != nil {
		t.Fatal(err)
	}
	if err := p.publishPorts([]string{"9000"}); err == nil {
		t.Fatal("overwrote a service with the reserved name")
	}
	q, err := planDeployment()
	if err != nil {
		t.Fatal(err)
	}
	q.Name = strings.Repeat("x", 129)
	if err := q.publishPorts([]string{"9000"}); err == nil {
		t.Fatal("accepted an invalid project name")
	}
	q.Name = "shop-production"
	if err := q.publishPorts([]string{"9000:invoices:8000/udp"}); err != nil {
		t.Fatal(err)
	}
	if q.Services[portProxyService]["depends_on"].(map[string]map[string]string)["invoices"]["condition"] != "service_started" || q.Services["app"]["networks"] != nil {
		t.Fatal("unexpected worker dependency")
	}
}

// TestDeploymentSavedPorts preserves host listeners for repeat deployments without moving them to another host.
func TestDeploymentSavedPorts(t *testing.T) {
	target := deploymentTarget{Project: "shop-production", Host: "ops@host", Publish: "9000:app:7000/udp"}
	cmd := Cmd{}
	if err := cmd.resolveTarget(target); err != nil || !slices.Equal(cmd.Publish, []string{target.Publish}) {
		t.Fatalf("host listeners: %+v, %v", cmd, err)
	}
	if err := (&Cmd{Host: "ops@another"}).resolveTarget(target); err == nil {
		t.Fatal("reused ports on a different host")
	}
	if err := (&Cmd{Host: "ops@another", Publish: []string{"none"}}).resolveTarget(target); err != nil {
		t.Fatal(err)
	}
	if (&Cmd{Publish: []string{"9000"}}).firstRun(deploymentTarget{}) {
		t.Fatal("explicit port requested an interactive deployment")
	}
	release := deploymentRelease{Daemon: "d", Project: target.Project, Apps: []string{"app"}, Manifest: deploymentHeader + "services: {forj-ports: {build: ./image-transport}}", Binding: deploymentHeader, Publish: target.Publish}
	if !release.compatible(release) || !slices.Equal(release.runtimeServices(), []string{"app", portProxyService}) {
		t.Fatal("same listeners must permit recovery")
	}
	prior := release
	prior.Publish = ""
	if prior.compatible(release) || !slices.Equal(prior.runtimeServices(), []string{"app"}) {
		t.Fatal("rollback must not re-expose old listeners")
	}
	if err := release.checkBuildFiles(); err == nil || !strings.Contains(err.Error(), portProxyService) {
		t.Fatalf("missing transport image was not detected: %v", err)
	}
}

// TestDeploymentRejectsBusyPortBeforeBuild catches expensive or stateful work before a known conflict.
func TestDeploymentRejectsBusyPortBeforeBuild(t *testing.T) {
	t.Setenv("DOCKER_CONTEXT", "fixture")
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	writePreviewFixture(t, "cli, web_api")
	t.Setenv("ID", strings.Repeat("a", 64))
	if err := os.WriteFile("deploy.yaml", []byte("targets:\n  production:\n    context: fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	const docker = `#!/bin/sh
if [ "$1" = --context ]; then shift 2; fi
case "$1 $2" in
 "compose version") echo '2.26.1';;
 "info --format") echo 'amd64 host';;
 "volume ls") ;;
 "ps -a") test "$3" = --filter && test "${4#name=}" != "$4";;
 "ps --no-trunc") echo "$ID|||";;
 "container inspect") echo '{"8080/tcp":[{"HostIp":"127.0.0.1","HostPort":"9000"}]}';;
 *) exit 1;;
esac`
	if err := os.WriteFile(filepath.Join(os.Getenv("PATH"), "docker"), []byte(docker), 0700); err != nil {
		t.Fatal(err)
	}
	err := commandtest.Execute(t.Context(), []string{"deploy", "--target", "production", "--publish", "9000:3000/tcp", "--no-interaction"}, &Cmd{})
	if err == nil || !strings.Contains(err.Error(), "TCP port 9000 is already published") {
		t.Fatal(err)
	}
	if _, err := os.Stat(deploymentDir); !os.IsNotExist(err) {
		t.Fatal("conflict created a production bundle")
	}
}

// TestDeploymentPortConflicts distinguishes the Project's proxy from unrelated publishers on the selected daemon.
func TestDeploymentPortConflicts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	const script = `#!/bin/sh
test "$1 $2" = "--host ssh://ops@lab" || exit 2
shift 2
case "$1 $2" in
 "ps --no-trunc")
  case "$*" in *"--filter publish=9000/tcp --filter publish=7000/udp") ;; *) exit 3;; esac
  test "$MODE" != ps || exit 4
  printf '%s' "$ROWS";;
 "container inspect")
  test "$5 $6" = "-- $ID" && test "$MODE" != inspect || exit 5
  printf '%s' "$BINDINGS";;
 *) exit 6;;
esac`
	if err := os.WriteFile("docker", []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("a", 64)
	t.Setenv("ID", id)
	if err := checkPortConflicts(t.Context(), nil, "shop", nil); err != nil {
		t.Fatalf("private deployment queried Docker for ports: %v", err)
	}
	own := id + "|shop|shop|forj-ports"
	other := id + "|other|other|forj-ports"
	tcp := `{"3000/tcp":[{"HostIp":"127.0.0.1","HostPort":"9000"}]}`
	for _, tc := range []struct{ mode, rows, bindings, want string }{
		{"free", "", "", ""},
		{"reuse", own, "", ""},
		{"sibling", id + "|shop|shop|app", tcp, "TCP port 9000"},
		{"foreign", own + "\n" + other, tcp, "--publish"},
		{"unmanaged", id + "|||", `{"5000/udp":[{"HostIp":"0.0.0.0","HostPort":"7000"}]}`, "UDP port 7000"},
		{"ipv6", other, `{"80/tcp":[{"HostIp":"::1","HostPort":"9000"}]}`, ""},
		{"other ports", other, `{"80/udp":[{"HostIp":"0.0.0.0","HostPort":"9000"}],"80/tcp":null}`, ""},
		{"ps", "", "", "proxy ps"},
		{"bad id", "short|||", "", "cannot identify"},
		{"inspect", other, "", "proxy container"},
		{"malformed", other, "{", "read published Docker ports"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Setenv("ROWS", tc.rows)
			t.Setenv("MODE", tc.mode)
			t.Setenv("BINDINGS", tc.bindings)
			err := checkPortConflicts(t.Context(), []string{"--host", "ssh://ops@lab"}, "shop", []string{"tcp:9000", "udp:7000"})
			if (err != nil) != (tc.want != "") || err != nil && !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
		})
	}
	t.Setenv("ROWS", other)
	t.Setenv("BINDINGS", `{"80/tcp":[{"HostIp":"::1","HostPort":"9000"}]}`)
	err := checkPortConflicts(t.Context(), []string{"--host", "ssh://ops@lab"}, "", []string{"tcp:9000", "udp:7000"})
	if err == nil || !strings.Contains(err.Error(), "TCP port 9000") {
		t.Fatalf("shared proxy missed an IPv6 conflict: %v", err)
	}
}

// TestRemovePortProxy checks the service, Project and ownership labels before withdrawing listeners.
func TestRemovePortProxy(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	t.Setenv("LOG", filepath.Join(dir, "log"))
	const docker = `#!/bin/sh
echo "$*" >>"$LOG"
if [ "$1" = "$FAIL" ] || [ "$1 $2" = "$FAIL" ]; then exit 1; fi
case "$*" in
"ps -aq --no-trunc --filter label=com.docker.compose.project=game --filter label=com.docker.compose.service=forj-ports --filter label=dev.goforj.ports=game") echo "$MATCH";;
"network ls -q --no-trunc --filter label=com.docker.compose.project=game --filter label=com.docker.compose.network=ports --filter label=dev.goforj.ports=game") echo "$MATCH";;
"stop id"|"rm id"|"network rm id") ;;
*) exit 2 ;;
esac
`
	if err := os.WriteFile("docker", []byte(docker), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		match, fail string
		calls       int
	}{{"", "", 2}, {"id", "", 5}, {"id", "ps", 1}, {"id", "stop", 2}, {"id", "rm", 3}, {"id", "network ls", 4}, {"id", "network rm", 5}} {
		t.Setenv("MATCH", tc.match)
		t.Setenv("FAIL", tc.fail)
		if err := checkSavedPorts(t.Context(), nil, "game", "staging"); (err != nil) != (tc.match != "" || tc.fail == "ps") {
			t.Errorf("match %q, failure %q, port preflight %v", tc.match, tc.fail, err)
		}
		if err := os.WriteFile("log", nil, 0600); err != nil {
			t.Fatal(err)
		}
		err := removePortProxy(t.Context(), nil, "game")
		raw, readErr := os.ReadFile("log")
		if (err != nil) != (tc.fail != "") || readErr != nil || strings.Count(string(raw), "\n") != tc.calls {
			t.Errorf("trace %q, error %v", raw, err)
		}
	}
}

// TestPortWithdrawalOverride verifies the operator can correct a retained
// proxy override before a failed deployment changes host history.
func TestPortWithdrawalOverride(t *testing.T) {
	for _, tc := range []struct{ input, hint string }{
		{"missing", "compose.override.yaml"},
		{"services: [", "read compose.override.yaml"},
		{"services: {forj-ports: {ports: !reset []}}", "remove forj-ports from deploy/staging/compose.override.yaml"},
		{"services: {app: {restart: always}}", ""},
		{"", ""},
	} {
		t.Run(tc.input, func(t *testing.T) {
			stack := newDeploymentStack("shop-staging")
			stack.work = &releaseWork{dir: t.TempDir()}
			plan := deploymentPlan{deploymentStack: &stack, targetName: "staging", override: true}
			if tc.input != "missing" {
				writeOverrideInput(t, stack.work.dir, "compose.override.yaml", tc.input)
			}
			err := plan.configurePorts([]string{"none"})
			if tc.hint == "" && err != nil || tc.hint != "" && (err == nil || !strings.Contains(err.Error(), tc.hint)) {
				t.Fatalf("withdrawal error %v, want %q", err, tc.hint)
			}
		})
	}
}
