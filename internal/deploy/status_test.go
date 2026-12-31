package deploy

import (
	"context"
	"encoding/json"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"goforj.dev/console"
	"goforj.dev/internal/testkit"
)

// TestDeploymentCertificate handles delayed issuance, cancellation and malformed ingress responses.
func TestDeploymentCertificate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	const docker = `#!/bin/sh
test "$*" = "--host ssh://host exec forj-ingress ingress status --domain shop.test" || exit 2
if [ "$MODE" = pending ]; then exit 1; fi
if [ "$MODE" = incomplete ]; then echo '{"issuer":"Lab CA"}';exit;fi
if [ "$MODE" = invalid ]; then echo not-json;exit;fi
if [ ! -f issued ]; then : >issued;exit 1;fi
echo '{"domain":"shop.test","issuer":"Lab CA","expires":"2028-06-01T12:00:00Z"}'
`
	if err := os.WriteFile("docker", []byte(docker), 0700); err != nil {
		t.Fatal(err)
	}
	stack := deploymentStack{Domain: "shop.test"}
	args := []string{"--host", "ssh://host"}
	if got := stack.waitCertificate(t.Context(), args); got == nil || got.Issuer != "Lab CA" || got.Expires.Year() != 2028 {
		t.Fatalf("expected a certificate after retry: %+v", got)
	}
	t.Setenv("MODE", "incomplete")
	if _, err := stack.certificate(t.Context(), args); err == nil || !strings.Contains(err.Error(), "missing expiry") {
		t.Fatalf("expected a missing expiry error: %v", err)
	}
	t.Setenv("MODE", "invalid")
	if got := stack.waitCertificate(t.Context(), args); got != nil {
		t.Fatalf("accepted invalid certificate response: %+v", got)
	}
	t.Setenv("MODE", "pending")
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if got := stack.waitCertificate(ctx, args); got != nil || ctx.Err() == nil {
		t.Fatalf("expected pending issuance to respect cancellation: %+v", got)
	}
}

// TestDeploymentReconnectedRoute checks the App through the local TLS listener after a network outage.
func TestDeploymentReconnectedRoute(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	const docker = `#!/bin/sh
test "$1 $2 $3 $4" = "--host ssh://host exec forj-ingress" || exit 2
case "$5" in
  ingress) echo '{"domain":"shop.test","issuer":"Lab CA","expires":"2028-06-01T12:00:00Z"}' ;;
  sh) shift 5; exec /bin/sh "$@" ;;
  *) exit 2 ;;
esac`
	const curl = `#!/bin/sh
printf '%s\n' "$@" > args
if [ "$RESPONSE" = failure ]; then echo "failed TLS" >&2; exit 60; fi
echo "$RESPONSE"`
	for name, script := range map[string]string{"docker": docker, "curl": curl} {
		if err := os.WriteFile(name, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ response, want string }{
		{"200", ""}, {"302", "got \"302\""}, {"502", "got \"502\""}, {"failure", "failed TLS"},
	} {
		t.Run(tc.response, func(t *testing.T) {
			t.Setenv("RESPONSE", tc.response)
			stack := deploymentStack{Domain: "shop.test", probeNGINX: true}
			engine := deploymentEngine{args: []string{"--host", "ssh://host"}}
			err := (Cmd{}).report(t.Context(), &deploymentPlan{deploymentStack: &stack}, &hostDeployment{engine: engine})
			if (err == nil) != (tc.want == "") || err != nil && (!strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "forj deploy:status")) {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
		})
	}
	raw, err := os.ReadFile("args")
	if err != nil {
		t.Fatal(err)
	}
	args := string(raw)
	if !strings.Contains(args, "--noproxy\n*\n--resolve\nshop.test:443:127.0.0.1\n") || !strings.HasSuffix(args, "https://shop.test/-/ready\n") {
		t.Fatalf("probe left the local proxy: %s", args)
	}
}

// TestDeploymentCertificateUnavailableReport gives provider-neutral diagnostics when TLS is not ready.
func TestDeploymentCertificateUnavailableReport(t *testing.T) {
	var out strings.Builder
	original := deploymentProgress
	t.Cleanup(func() { deploymentProgress = original })
	deploymentProgress = console.New(console.Config{Stdout: &out, Stderr: &out})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	stack := deploymentStack{Name: "shop", Domain: "shop.test", proxyEngine: "GoForj Ingress"}
	if err := (Cmd{}).report(ctx, &deploymentPlan{deploymentStack: &stack}, &hostDeployment{}); err != nil {
		t.Fatal(err)
	}
	raw := out.String()
	for _, want := range []string{"Certificate not verified yet", "forj deploy:status", "docker logs --tail 50 forj-ingress on the Docker host"} {
		if !strings.Contains(raw, want) {
			t.Fatalf("missing %q in %s", want, raw)
		}
	}
	for _, unwanted := range []string{"Check DNS", "ports 80 and 443", "TLS verified", "issuance", "/etc/forj/ingress.yml"} {
		if strings.Contains(raw, unwanted) {
			t.Fatalf("unexpected %q in %s", unwanted, raw)
		}
	}
}

// TestDeploymentServices keeps the report useful for stopped, missing and scaled services.
func TestDeploymentServices(t *testing.T) {
	raw := `{"service":"worker","state":"running","status":"Up 2 minutes"}
{"service":"app","state":"running","status":"Up 2 minutes (unhealthy)"}
{"service":"app","state":"running","status":"Up 2 minutes (healthy)"}
{"service":"cache","state":"running","status":"Up 1 second (health: starting)"}
{"service":"admin","oneoff":"True","state":"running"}`
	services, err := deploymentServices(raw, []string{"app", "worker", "admin"})
	if err != nil || len(services) != 5 || services[0].State != "missing" || services[1].Health != "unhealthy" || services[2].Health != "healthy" || services[3].Health != "starting" || services[4].Health != "" {
		t.Fatalf("%+v %v", services, err)
	}
	if _, err := deploymentServices("not json", nil); err == nil {
		t.Fatal("invalid Docker output accepted")
	}
}

// TestDeploymentRestartCounts checks worker recovery hints without extra calls on healthy HTTP stacks.
func TestDeploymentRestartCounts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	const docker = `#!/bin/sh
echo "$*" >> calls
test "$*" = 'inspect --type container --format {{.RestartCount}} -- worker-1 task-1' || exit 4
test "$COUNTS" != failed || exit 3
echo "$COUNTS"`
	if err := os.WriteFile("docker", []byte(docker), 0700); err != nil {
		t.Fatal(err)
	}
	apps := []string{"app", "worker", "task"}
	status := deploymentStatus{Services: []serviceStatus{
		{Service: "app", State: "running", ID: "healthy-1", Health: "healthy"},
		{Service: "db", State: "running", ID: "dependency-1"},
		{Service: "missing", State: "missing"},
	}}
	inspectRestarts(t.Context(), nil, apps, status.Services)
	if _, err := os.Stat("calls"); !os.IsNotExist(err) {
		t.Fatal("extra inspection for healthy services")
	}
	status.Services = append(status.Services, serviceStatus{Service: "worker", State: "running", ID: "worker-1"}, serviceStatus{Service: "task", State: "restarting", ID: "task-1"})
	for _, counts := range []string{"failed", "5", "-1 invalid", "3 5"} {
		t.Setenv("COUNTS", counts)
		inspectRestarts(t.Context(), nil, apps, status.Services)
		if counts != "3 5" {
			if status.Services[3].RestartCount != nil || status.Services[4].RestartCount != nil {
				t.Fatal("invented a restart count")
			}
			continue
		}
		var out strings.Builder
		status.print(&out, apps)
		status.printLogHint(&out)
		for _, hint := range []string{"restarts 3", "restarts 5", "forj use production logs -f worker"} {
			if !strings.Contains(out.String(), hint) {
				t.Fatal(out.String())
			}
		}
	}
}

// TestDeploymentStatusHistory ensures a release never exposes generated credentials or input fingerprints.
func TestDeploymentStatusHistory(t *testing.T) {
	r := deploymentRelease{Manifest: "private descriptor", Inputs: "sensitive", Binding: "secret", Revision: "abcd", DeployedAt: "2026-12-24T12:00:00Z"}
	s := deploymentStatus{Project: "shop", Host: "demo", Domain: "shop.test", Ingress: "managed", Upstream: "shop-web:3000", Current: r.summary(), Services: []serviceStatus{{Service: "app", State: "missing"}}}
	previous := deploymentRelease{Manifest: "old"}.summary()
	s.Previous = &previous
	var out strings.Builder
	s.print(&out, []string{"app"})
	if err := json.NewEncoder(&out).Encode(s); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"missing", "Current", "Previous", "abcd", "https://shop.test/-/ready", "certificate unavailable", "2026-12-24", "forj use production up"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in %s", want, out.String())
		}
	}
	for _, secret := range []string{r.Manifest, r.Inputs, r.Binding} {
		if strings.Contains(out.String(), secret) {
			t.Fatalf("exposed %s", secret)
		}
	}
}

// TestDeploymentRecoveryAcrossCheckouts avoids suggesting startup when the live guard will refuse it.
func TestDeploymentRecoveryAcrossCheckouts(t *testing.T) {
	for _, tc := range []struct{ state, reason, hint string }{
		{"different", "a different live release", "Check    forj use production ps -a"},
		{"incomplete", "all services match one release", "Check    forj use production ps -a"},
		{"mixed", "all services match one release", "Check    forj use production ps -a"},
		{"missing", "without a live release", "Start    forj use production up"},
		{"unverified", "could not be verified", "Check    forj use production ps -a"},
	} {
		status := deploymentStatus{LiveState: tc.state, Previous: &releaseStatus{}, Services: []serviceStatus{{Service: "app", State: "missing"}}}
		status.RollbackReason = status.rollbackReason(deploymentHistory{}, deploymentTarget{})
		var out strings.Builder
		status.print(&out, []string{"app"})
		got := out.String()
		if !strings.Contains(got, tc.reason) || !strings.Contains(got, tc.hint) ||
			strings.Count(got, "forj ") != strings.Count(tc.hint, "forj ") || strings.Contains(got, "forj deploy:status") {
			t.Errorf("%s: %s", tc.state, got)
		}
	}
}

// TestStatusMissingServices recommends startup only when every surviving build still belongs to the saved release.
func TestStatusMissingServices(t *testing.T) {
	build := strings.Repeat("a", 64)
	active := deploymentRelease{
		ID: strings.Repeat("c", 64), Apps: []string{"app", "worker"},
		Manifest: "services:\n  app:\n    labels:\n      dev.goforj.build: " + build + "\n",
	}
	for _, tc := range []struct{ surviving, want, avoid string }{
		{build, "forj use staging up", "ps -a"},
		{strings.Repeat("b", 64), "forj use staging ps -a", "staging up"},
	} {
		status := deploymentStatus{Target: "staging", Services: []serviceStatus{
			{Service: "app", State: "running", build: tc.surviving},
			{Service: "worker", State: "missing"},
		}}
		status.observeRelease(active)
		var out strings.Builder
		status.printRecovery(&out, active.Apps)
		if got := out.String(); status.LiveState != "incomplete" || !strings.Contains(got, tc.want) || strings.Contains(got, tc.avoid) {
			t.Errorf("state %s, surviving %.12s: %s", status.LiveState, tc.surviving, got)
		}
	}
}

// TestDeploymentRecoveryAfterSwitch covers interruptions on either side of moving HTTPS back to the main App.
func TestDeploymentRecoveryAfterSwitch(t *testing.T) {
	for _, upstream := range []string{"shop-handoff:3000", "shop-web:3000"} {
		s := deploymentStatus{Project: "shop", Domain: "shop.test", Ingress: "managed", Upstream: upstream, LiveState: "different"}
		var out strings.Builder
		s.printRecovery(&out, []string{"app"})
		if got := out.String(); strings.Contains(got, "forj deploy") ||
			!strings.Contains(got, "forj-deploy-state-shop") || !strings.Contains(got, "any active deployment") || strings.Contains(got, "checkout") {
			t.Errorf("%s: %s", upstream, got)
		}
		s.rollingBack = true
		out.Reset()
		s.printRecovery(&out, []string{"app"})
		if out.Len() != 0 {
			t.Errorf("rollback should keep its own recovery advice: %s", out.String())
		}
	}
}

// TestDeploymentStatusTargetHints keeps every suggested operation on the inspected target.
func TestDeploymentStatusTargetHints(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status deploymentStatus
		want   string
	}{
		{"rollback", deploymentStatus{RollbackAvailable: true}, "Rollback forj deploy:rollback --target staging"},
		{"resume rollback", deploymentStatus{RollbackAvailable: true, rollingBack: true}, "forj deploy:rollback --target staging  (finish the interrupted rollback)"},
		{"different live release", deploymentStatus{LiveState: "different"}, "Check    forj use staging ps -a"},
		{"repair", deploymentStatus{LiveState: "mixed"}, "Check    forj use staging ps -a"},
		{"stopped", deploymentStatus{Services: []serviceStatus{{Service: "app", State: "exited"}}}, "Start    forj use staging up"},
		{"restarting", deploymentStatus{Services: []serviceStatus{{Service: "app", State: "restarting"}}}, "Logs     forj use staging logs -f app"},
		{"logs", deploymentStatus{Services: []serviceStatus{{Service: "app", ID: "one", State: "running"}}}, "Logs     forj deploy:status --target staging --logs"},
		{"certificate", deploymentStatus{Project: "shop", Domain: "shop.test", Ingress: "managed", Upstream: "shop-web:3000"}, "then retry forj deploy:status --target staging"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.status.Target = "staging"
			var out strings.Builder
			tc.status.print(&out, []string{"app"})
			tc.status.printLogHint(&out)
			if !strings.Contains(out.String(), tc.want) || strings.Contains(out.String(), "production") || strings.Contains(out.String(), "checkout") {
				t.Fatalf("expected %q in %s", tc.want, out.String())
			}
		})
	}
}

// TestDeploymentRecoveryHints distinguishes stopped Apps from completed migrations and healthy replicas.
func TestDeploymentRecoveryHints(t *testing.T) {
	up := serviceStatus{Service: "app", ID: "ok", State: "running"}
	stopped := serviceStatus{Service: "app", ID: "old", State: "exited"}
	for _, tc := range []struct {
		name        string
		services    []serviceStatus
		start, logs bool
	}{
		{"removed", []serviceStatus{{Service: "app", State: "missing"}}, true, false},
		{"stopped", []serviceStatus{stopped}, true, true},
		{"created", []serviceStatus{{Service: "app", ID: "new", State: "created"}}, true, true},
		{"scaled", []serviceStatus{stopped, up}, false, true},
		{"unhealthy", []serviceStatus{{Service: "app", ID: "bad", State: "running", Health: "unhealthy"}}, false, true},
		{"migration done", []serviceStatus{up, {Service: "migrate_app", ID: "migration", State: "exited"}}, false, true},
		{"only database", []serviceStatus{{Service: "database_app", ID: "db", State: "running"}}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			status := deploymentStatus{Services: tc.services}
			status.print(&out, []string{"app"})
			status.printLogHint(&out)
			if strings.Contains(out.String(), "forj use production up") != tc.start || strings.Contains(out.String(), "forj deploy:status --logs") != tc.logs {
				t.Fatal(out.String())
			}
		})
	}
}

// TestDeploymentIngressHints distinguishes a missing route from certificate issuance and a stopped App.
func TestDeploymentIngressHints(t *testing.T) {
	for _, tc := range []struct {
		ingress, upstream string
		repair, logs      bool
	}{
		{"unavailable", "", true, false},
		{"managed", "shop-handoff:3000", true, false},
		{"managed", "shop-web:3000", false, true},
		{"legacy Caddy", "", false, false},
	} {
		t.Run(tc.ingress+" "+tc.upstream, func(t *testing.T) {
			s := deploymentStatus{Project: "shop", Domain: "shop.test", Ingress: tc.ingress, Upstream: tc.upstream}
			var out strings.Builder
			s.print(&out, []string{"app"})
			if strings.Contains(out.String(), "Repair   forj deploy") != tc.repair ||
				strings.Contains(out.String(), "forj use production up") == tc.repair ||
				strings.Contains(out.String(), "docker logs --tail 50 forj-ingress on the Docker host") != tc.logs ||
				strings.Contains(out.String(), "ports 80 and 443") {
				t.Fatal(out.String())
			}
			s.Certificate = &deploymentCertificate{Issuer: "Lab CA"}
			out.Reset()
			s.print(&out, []string{"app"})
			if strings.Contains(out.String(), "docker logs --tail 50 forj-ingress") || !strings.Contains(out.String(), "Lab CA") {
				t.Fatal(out.String())
			}
		})
	}
}

// TestDeploymentStatusInspection coordinates real subprocesses without relying on wall-clock timings.
func TestDeploymentStatusInspection(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	const docker = `#!/bin/sh
case "$1" in
ps)
  if [ "$MODE" = failed ]; then exit 3; fi
  if [ "$MODE" = malformed ]; then echo invalid; exit; fi
  if [ "$MODE" = private ]; then exit; fi
  : >services
  while [ ! -e routes ]; do /bin/sleep 0.02; done
  echo '{"id":"one","service":"app","state":"running"}';;
exec)
  : >routes
  while [ ! -e services ]; do /bin/sleep 0.02; done
  echo '[]';;
*) exit 1;;
esac`
	if err := os.WriteFile("docker", []byte(docker), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	status := deploymentStatus{Project: "shop", Ingress: "loopback"}
	t.Setenv("MODE", "private")
	if err := status.inspect(ctx, nil, []string{"app"}); err != nil || status.Ingress != "loopback" || len(status.Services) != 1 || status.Services[0].State != "missing" {
		t.Fatalf("private status: %+v, %v", status, err)
	}
	if _, err := os.Stat("routes"); !os.IsNotExist(err) {
		t.Fatal("queried ingress for a private Project")
	}
	t.Setenv("MODE", "public")
	status.Domain = "shop.test"
	if err := status.inspect(ctx, nil, []string{"app"}); err != nil || status.Ingress != "unavailable" || len(status.Services) != 1 || status.Services[0].ID != "one" {
		t.Fatalf("missing route: %+v, %v", status, err)
	}
	var out strings.Builder
	status.print(&out, []string{"app"})
	if !strings.Contains(out.String(), "retry forj deploy:unroute") || !strings.Contains(out.String(), "restore public HTTPS") || strings.Contains(out.String(), "Repair   forj deploy") {
		t.Fatalf("missing route needs an explicit choice: %s", out.String())
	}
	for _, mode := range []string{"failed", "malformed"} {
		t.Setenv("MODE", mode)
		if err := status.inspect(ctx, nil, []string{"app"}); err == nil {
			t.Fatalf("accepted %s Docker output", mode)
		}
	}
}

// TestDeployStatusCommand inspects host-owned state from a checkout with no production bundle.
func TestDeployStatusCommand(t *testing.T) {
	const docker = `"ps -a")
 case "$*" in
 *'name=^/forj-(ingress|proxy)$'*) echo 'running forj-proxy v1';;
 *) echo '{"service":"app","id":"BBBB","state":"running","status":"Up (healthy)","build":"AAAA"}';;
 esac;;
"exec forj-proxy") printf 'shop.test {\n reverse_proxy shop-production-web:3000 {\n';;
"ps -q"|"ps -aq")
 if [ "$MODE" = lookup-failed ]; then exit 1; fi
 echo "$ROLLBACK_ID";;
"exec forj-ingress")
 if [ "$MODE" = legacy ]; then exit 1; fi
 case "$4" in
 list) case "$MODE" in
 rollback|lookup-failed) echo '[{"project":"shop-production","domain":"shop.test","upstream":"shop-production-handoff:3000"}]';;
 *) echo '[{"project":"shop-production","domain":"shop.test","upstream":"shop-production-web:3000"}]';;
 esac;;
 status) case "$MODE" in
 pending) exit 1;;
 invalid) echo invalid;;
 *) echo '{"issuer":"Lab CA","expires":"2027-01-01T00:00:00Z"}';;
 esac;;
 *) exit 2;;
 esac;;
"logs --tail") test "$*" = 'logs --tail 20 BBBB' && test "$MODE" != logfailure;;
`
	host := fakeHost(t, docker)
	t.Setenv("MODE", "ready")
	t.Setenv("ROLLBACK_ID", "")
	check := func(cmd StatusCmd, want string) {
		t.Helper()
		err := cmd.Run(t.Context())
		if (want != "") != (err != nil) || err != nil && !strings.Contains(err.Error(), want) {
			t.Fatalf("expected %q, got %v", want, err)
		}
	}
	check(StatusCmd{JSON: true, Logs: true}, "choose")
	check(StatusCmd{Target: "missing"}, "no target")
	active := host.record.History.Active
	host.record.Pending = &pendingRelease{Release: active, Environment: host.record.Environment}
	host.record.History = deploymentHistory{}
	writeFakeHost(t, host)
	check(StatusCmd{}, "unfinished first deployment")
	host.record.Pending = nil
	host.record.History.Active = active
	host.record.History.Active.Domain = "shop.test"
	host.record.History.Active.Ingress = "managed"
	writeFakeHost(t, host)
	t.Setenv("FORJ_FAKE_DAEMON", "other")
	check(StatusCmd{}, "does not match this Docker daemon")
	t.Setenv("FORJ_FAKE_DAEMON", "prod")
	for _, mode := range []string{"ready", "legacy", "pending"} {
		t.Setenv("MODE", mode)
		output := testkit.CaptureStdout(t, func() { check(StatusCmd{Logs: true}, "") })
		if strings.Contains(output, "forj deploy:status --logs") || !strings.Contains(output, "app logs") {
			t.Fatalf("expected logs without a redundant command: %s", output)
		}
		check(StatusCmd{JSON: true}, "")
	}
	t.Setenv("MODE", "invalid")
	check(StatusCmd{}, "read ingress certificate")
	t.Setenv("MODE", "logfailure")
	check(StatusCmd{Logs: true}, "logs for app")
	previous := host.record.History.Active
	previous.Manifest = strings.Replace(previous.Manifest, "build:", "environment: {API_HTTP_PORT: '3000'}\n    build:", 1)
	host.record.History.Previous = previous
	host.record.History.Active = previous
	host.record.History.Active.Manifest += "\n# newer release"
	writeFakeHost(t, host)
	t.Setenv("MODE", "lookup-failed")
	for _, logs := range []bool{false, true} {
		output := testkit.CaptureStdout(t, func() {
			check(StatusCmd{Logs: logs}, "check the temporary rollback App")
		})
		if !strings.Contains(output, "Up (healthy)") || !strings.Contains(output, "could not verify the temporary rollback App") ||
			strings.Contains(output, "Repair ") || strings.Contains(output, "app logs · "+strings.Repeat("b", 64)) != logs {
			t.Fatalf("lost service diagnostics after rollback lookup failure: %s", output)
		}
	}
	rawFailure := testkit.CaptureStdout(t, func() { check(StatusCmd{JSON: true}, "") })
	var failure deploymentStatus
	if err := json.Unmarshal([]byte(rawFailure), &failure); err != nil || failure.RollbackAvailable ||
		!strings.Contains(failure.RollbackReason, "could not verify the temporary rollback App") || len(failure.Services) != 1 {
		t.Fatalf("expected the failed check in JSON, got %s, %v", rawFailure, err)
	}
	t.Setenv("MODE", "rollback")
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	override := deploymentDir + "/compose.override.yaml"
	if err := os.WriteFile(override, []byte("services: {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"", strings.Repeat("a", 64)} {
		t.Setenv("ROLLBACK_ID", id)
		output := testkit.CaptureStdout(t, func() { check(StatusCmd{}, "") })
		if strings.Contains(output, "Rollback forj deploy:rollback --target production") != (id != "") ||
			strings.Contains(output, "Repair   forj deploy --target production") != (id == "") {
			t.Fatalf("unexpected recovery advice: %s", output)
		}
	}
	for _, path := range []string{override, deploymentDir, "deploy"} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("MODE", "lookup-failed")
	host.record.Override = []byte("services: {}\n")
	writeFakeHost(t, host)
	output := testkit.CaptureStdout(t, func() { check(StatusCmd{}, "") })
	if strings.Contains(output, "finish the interrupted rollback") {
		t.Fatalf("claimed an HTTP handoff for an overridden host release: %s", output)
	}
	host.record.Override = nil
	writeFakeHost(t, host)
	t.Setenv("MODE", "ready")
	t.Setenv("DOCKER_CONTEXT", "unrelated-development")
	stateBefore, err := os.ReadFile("host.state")
	if err != nil {
		t.Fatal(err)
	}
	raw := testkit.CaptureStdout(t, func() { check(StatusCmd{Target: "production", JSON: true}, "") })
	var status deploymentStatus
	if err := json.Unmarshal([]byte(raw), &status); err != nil || status.Host != `Docker context "fixture"` || status.Project != host.project || !status.RollbackAvailable {
		t.Fatalf("unexpected host status: %s, %v", raw, err)
	}
	if strings.Contains(raw, "APP_KEY=fixture") || strings.Contains(raw, host.record.History.Active.Inputs) || strings.Contains(raw, "FROM scratch") {
		t.Fatalf("status exposed host settings or build inputs: %s", raw)
	}
	stateAfter, err := os.ReadFile("host.state")
	if err != nil || string(stateBefore) != string(stateAfter) {
		t.Fatalf("status changed host state: %v", err)
	}
	for _, path := range []string{deploymentDir, "_data/forj/production-releases.json"} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("created checkout deployment state at %s: %v", path, err)
		}
	}
	if _, err := os.Stat("changes"); !os.IsNotExist(err) {
		t.Fatalf("status changed the deployment: %v", err)
	}
}

// TestRestoredAccess keeps a successful rollback usable even when the next
// Docker query fails or the SSH host publishes a different port.
func TestRestoredAccess(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	restore := func(release deploymentRelease, services []serviceStatus) string {
		t.Helper()
		var out strings.Builder
		host := &hostDeployment{destination: destination{name: "staging"}, engine: deploymentEngine{args: []string{"--host", "ssh://dev@host"}}}
		host.shared.Host = "dev@host"
		release.printRestoredAccess(t.Context(), &out, host, services)
		return out.String()
	}
	release := deploymentRelease{Project: "shop", Apps: []string{"app"}, Manifest: "services: {app: {environment: {API_HTTP_PORT: '3000'}}}"}
	if got := restore(release, nil); !strings.Contains(got, "forj deploy:status --target staging") {
		t.Fatalf("missing lookup fallback: %s", got)
	}
	release.Domain = "shop.test"
	if got := restore(release, nil); got != "HTTPS    https://shop.test/-/ready\n" {
		t.Fatalf("missing public URL: %s", got)
	}
	release.Domain = ""
	services := []serviceStatus{{Service: "app", State: "running"}}
	if got := restore(release, services); !strings.Contains(got, "forj deploy:status --target staging") {
		t.Fatalf("missing port fallback: %s", got)
	}
	services[0].Ports = "127.0.0.1:42001->3000/tcp"
	if got := restore(release, services); !strings.Contains(got, "http://127.0.0.1:42001/-/ready") || !strings.Contains(got, "ssh -N -L 127.0.0.1:42001:127.0.0.1:42001 -o ExitOnForwardFailure=yes dev@host") {
		t.Fatalf("lost the retry's verified addresses: %s", got)
	}
	release.Ingress = "external"
	if got := restore(release, services); !strings.Contains(got, "internal port 3000") || strings.Contains(got, "Tunnel") {
		t.Fatalf("incorrect external proxy guidance: %s", got)
	}
	release.Ingress = ""
	release.Manifest = "services: {app: {}}"
	if got := restore(release, services); got != "" {
		t.Fatalf("unexpected HTTP guidance for a worker: %s", got)
	}
	if runtime.GOOS == "windows" {
		return
	}
	const docker = `#!/bin/sh
case "$*" in
  "--host ssh://dev@host ps -a "*label=com.docker.compose.project=shop*) echo '{"service":"app","state":"running","ports":"127.0.0.1:43001->3000/tcp"}' ;;
  *) exit 2 ;;
esac`
	if err := os.WriteFile(dir+"/docker", []byte(docker), 0700); err != nil {
		t.Fatal(err)
	}
	release.Manifest = "services: {app: {environment: {API_HTTP_PORT: '3000'}}}"
	if got := restore(release, nil); !strings.Contains(got, "http://127.0.0.1:43001/-/ready") || strings.Contains(got, "42001") {
		t.Fatalf("missing current port on the selected host: %s", got)
	}
}

// TestDeploymentAccess keeps private URLs tied to live App mappings after a port change.
func TestDeploymentAccess(t *testing.T) {
	release := deploymentRelease{Apps: []string{"app", "admin", "worker"}, Manifest: `services:
  app:
    environment: {API_HTTP_PORT: "3000"}
  admin:
    environment: {API_HTTP_PORT: "8080"}
  worker: {}
  db:
    environment: {API_HTTP_PORT: "3306"}`}
	status := deploymentStatus{Services: []serviceStatus{
		{Service: "app", State: "running", Ports: "3000/tcp, 127.0.0.1:1->3000/udp, 0.0.0.0:2->3000/tcp, 127.0.0.1:3->5000/tcp, 127.0.0.1:41001->3000/tcp"},
		{Service: "admin", State: "running", Ports: "127.0.0.1:41002->8080/tcp"},
		{Service: "app", State: "exited", Ports: "127.0.0.1:4->3000/tcp"},
		{Service: "worker", State: "running", Ports: "127.0.0.1:5->3000/tcp"},
		{Service: "db", State: "running", Ports: "127.0.0.1:6->3306/tcp"},
	}}
	var out strings.Builder
	status.resolveAccess(t.Context(), "dev@host:2222", release)
	status.printAccess(&out)
	raw, err := json.Marshal(status)
	if err != nil || !strings.Contains(string(raw), `"http_addresses":["127.0.0.1:41001"]`) || !strings.Contains(string(raw), `"tunnel":"ssh -N -L`) {
		t.Fatalf("missing connection details: %s %v", raw, err)
	}
	urls := "HTTP     app · http://127.0.0.1:41001/-/ready (Docker host)\nHTTP     admin · http://127.0.0.1:41002/-/ready (Docker host)\n"
	if got := out.String(); got != urls+"Tunnel   ssh -N -L 127.0.0.1:41001:127.0.0.1:41001 -L 127.0.0.1:41002:127.0.0.1:41002 -o ExitOnForwardFailure=yes -p 2222 dev@host\n" {
		t.Fatal(got)
	}
	out.Reset()
	status.Tunnel = ""
	status.printAccess(&out)
	if out.String() != urls {
		t.Fatal(out.String())
	}
	out.Reset()
	status.Ingress = "loopback"
	status.print(&out, release.Apps)
	if got := out.String(); !strings.Contains(got, urls) || strings.Contains(got, "Ingress ") || strings.Contains(got, "41002->") ||
		!strings.Contains(got, "127.0.0.1:1->3000/udp") || !strings.Contains(got, "127.0.0.1:6->3306/tcp") {
		t.Fatalf("duplicate HTTP details or missing custom bindings: %s", got)
	}
	out.Reset()
	status = deploymentStatus{Ingress: "loopback", Listeners: deploymentListeners{"tcp:9000": "admin:8080", "udp:9001": "app:3000"}}
	status.resolveAccess(t.Context(), "host", release)
	status.print(&out, release.Apps)
	if !strings.Contains(out.String(), "Public HTTP on TCP 9000 reaches admin:8080 without TLS") || strings.Count(out.String(), "without TLS") != 1 {
		t.Fatalf("missing HTTP exposure warning: %s", out.String())
	}
	out.Reset()
	status = deploymentStatus{Ingress: "external", Services: []serviceStatus{{Service: "app", State: "running", Ports: "127.0.0.1:41001->3000/tcp"}}}
	status.resolveAccess(t.Context(), "host", release)
	status.printAccess(&out)
	if out.String() != "HTTP     app · internal port 3000\n" || status.Tunnel != "" {
		t.Fatalf("unexpected external access: %s", out.String())
	}
	status = deploymentStatus{Ingress: "loopback", Services: []serviceStatus{{Service: "worker", State: "running"}}}
	status.resolveAccess(t.Context(), "host", deploymentRelease{Apps: []string{"worker"}, Manifest: release.Manifest})
	out.Reset()
	status.print(&out, []string{"worker"})
	if strings.Contains(out.String(), "Ingress") || strings.Contains(out.String(), "HTTP ") || !strings.Contains(out.String(), "worker") {
		t.Fatalf("worker-only service: %s", out.String())
	}
	out.Reset()
	release.Manifest = "broken"
	status.resolveAccess(t.Context(), "host", release)
	status.printAccess(&out)
	if out.Len() != 0 {
		t.Fatal(out.String())
	}
}

// TestDeploymentRollbackHint checks that status recommends recovery only for compatible inputs and routes.
func TestDeploymentRollbackHint(t *testing.T) {
	host := fakeHost(t, "")
	host.record.History.Active.Domain = "shop.test"
	host.record.History.Active.Ingress = "managed"
	host.record.History.Previous = host.record.History.Active
	if err := host.workingFiles(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.work.close() })
	h := host.record.History
	target := host.pinnedTarget()
	status := deploymentStatus{Project: target.Project, Domain: target.Domain, Ingress: "managed", Upstream: target.Project + "-web:3000", liveID: h.Active.ID, Previous: &releaseStatus{}}
	check := func(want string) {
		t.Helper()
		status.RollbackReason = status.rollbackReason(h, target)
		status.RollbackAvailable = status.RollbackReason == ""
		var out strings.Builder
		status.print(&out, nil)
		if !strings.Contains(out.String(), "Rollback ") || !strings.Contains(out.String(), want) {
			t.Fatalf("expected %q in %s", want, out.String())
		}
	}
	check("forj deploy:rollback")
	h.Active.Inputs = "altered settings"
	check("no compatible")
	h.Active.Inputs = h.Previous.Inputs
	status.Upstream = target.Project + "-handoff:3000"
	check("reconcile")
	status.rollingBack = true
	check("forj deploy:rollback")
	status.LiveState, status.liveID = "missing", ""
	check("forj deploy:rollback")
	status.LiveState, status.liveID = "current", h.Active.ID
	var out strings.Builder
	status.print(&out, []string{"app"})
	if strings.Contains(out.String(), "Repair") || strings.Contains(out.String(), "Start ") {
		t.Fatal(out.String())
	}
	status.rollingBack = false
	status.Ingress = "legacy Caddy"
	h.Previous.target = "stage-west"
	h.Previous.Manifest += "    environment: {API_HTTP_PORT: '3000'}\n"
	check("forj deploy --target stage-west")
	status.Upstream = target.Project + "-web:3000"
	check("forj deploy:rollback")
	h.Previous.Migrates = true
	check("Migrations disable automatic rollback and forj deploy:rollback")
	h.Previous.Migrates = false
	h.Previous.Domain = "previous.test"
	check("no compatible")
	if _, err := os.Stat(deploymentDir); !os.IsNotExist(err) {
		t.Fatalf("rollback eligibility required a checkout bundle: %v", err)
	}
}

// TestDeploymentStatusListener checks the live listener without treating an in-flight handoff as a stale route.
func TestDeploymentStatusListener(t *testing.T) {
	release := deploymentRelease{ID: "restored", Apps: []string{"app"}, Manifest: "services: {app: {environment: {API_HTTP_PORT: '4000'}}}"}
	for _, tc := range []struct{ upstream, route, live, want string }{
		{"shop-web:3000", "connected", release.ID, "wrong-port"},
		{"shop-web:4000", "connected", release.ID, "connected"},
		{"shop-web:3000", "connected", "other", "connected"},
		{"shop-web:3000", "disconnected", release.ID, "disconnected"},
		{"shop-handoff:3000", "handoff", release.ID, "handoff"},
	} {
		s := deploymentStatus{Target: "staging", Project: "shop", Domain: "shop.test", Ingress: "managed", RouteState: tc.route, Upstream: tc.upstream, liveID: tc.live}
		s.resolveAccess(t.Context(), "host", release)
		var out strings.Builder
		s.print(&out, release.Apps)
		if s.RouteState != tc.want || strings.Contains(out.String(), "port 4000. Run forj deploy --target staging") != (tc.want == "wrong-port") {
			t.Fatalf("%+v: %s", tc, out.String())
		}
	}
}
