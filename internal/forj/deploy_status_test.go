package forj

import (
	"encoding/json"
	"os"
	"runtime"
	"strings"
	"testing"
)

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

// TestDeploymentStatusHistory ensures a release never exposes generated credentials or input fingerprints.
func TestDeploymentStatusHistory(t *testing.T) {
	r := deploymentRelease{Manifest: "private descriptor", Inputs: "sensitive", Binding: "secret", Revision: "abcd", DeployedAt: "2026-12-24T12:00:00Z"}
	s := deploymentStatus{Project: "shop", Host: "demo", Domain: "shop.test", Ingress: "managed", Current: r.summary(), Services: []serviceStatus{{Service: "app", State: "missing"}}}
	previous := deploymentRelease{Manifest: "old"}.summary()
	s.Previous = &previous
	var out strings.Builder
	s.print(&out)
	if err := json.NewEncoder(&out).Encode(s); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"missing", "Current", "Previous", "abcd", "certificate unavailable", "2026-12-24", "deploy:status --logs"} {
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

// TestDeployStatusCommand exercises daemon identity and read-only queries without a Docker installation.
func TestDeployStatusCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	const docker = `#!/bin/sh
test "$1 $2" = "--host ssh://user@host" || exit 3
shift 2
case "$1" in
info) echo "$DAEMON";;
ps) echo '{"service":"app","id":"abc","state":"running","status":"Up (healthy)"}';;
exec)
 if [ "$MODE" = legacy ]; then exit 1; fi
 case "$4" in
 list) echo '[{"project":"shop","domain":"shop.test","upstream":"shop-web:3000"}]';;
 status) case "$MODE" in
 pending) exit 1;;
 invalid) echo invalid;;
 *) echo '{"issuer":"Lab CA","expires":"2027-01-01T00:00:00Z"}';;
 esac;;
 *) exit 2;;
 esac;;
inspect) echo v1;;
logs) test "$*" = 'logs --tail 20 abc' && test "$MODE" != logfailure;;
*) exit 2;;
esac`
	if err := os.WriteFile("docker", []byte(docker), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll("_data/forj", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	check := func(cmd DeployStatusCmd, want string) {
		t.Helper()
		err := cmd.Run(t.Context())
		if (want != "") != (err != nil) || err != nil && !strings.Contains(err.Error(), want) {
			t.Fatalf("expected %q, got %v", want, err)
		}
	}
	check(DeployStatusCmd{JSON: true, Logs: true}, "choose")
	check(DeployStatusCmd{}, "no matching release")
	stack := newDeploymentStack("shop")
	stack.Domain = "shop.test"
	if err := stack.bindSource("user@host"); err != nil {
		t.Fatal(err)
	}
	h := deploymentHistory{Active: deploymentRelease{Daemon: "daemon", Project: "shop", Manifest: "old"}}
	if err := h.record(deploymentRelease{Daemon: "daemon", Project: "shop", Manifest: "new", Apps: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DAEMON", "other")
	check(DeployStatusCmd{}, "daemon differs")
	t.Setenv("DAEMON", "daemon")
	for _, mode := range []string{"ready", "legacy", "pending"} {
		t.Setenv("MODE", mode)
		check(DeployStatusCmd{Logs: true}, "")
		check(DeployStatusCmd{JSON: true}, "")
	}
	t.Setenv("MODE", "invalid")
	check(DeployStatusCmd{}, "read ingress certificate")
	t.Setenv("MODE", "logfailure")
	check(DeployStatusCmd{Logs: true}, "logs for app")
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
	status.printAccess(&out, "dev@host:2222", release)
	urls := "HTTP     app · http://127.0.0.1:41001 (Docker host)\nHTTP     admin · http://127.0.0.1:41002 (Docker host)\n"
	if got := out.String(); got != urls+"Tunnel   ssh -N -L 127.0.0.1:41001:127.0.0.1:41001 -L 127.0.0.1:41002:127.0.0.1:41002 -p 2222 dev@host\n" {
		t.Fatal(got)
	}
	out.Reset()
	status.printAccess(&out, "", release)
	if out.String() != urls {
		t.Fatal(out.String())
	}
	out.Reset()
	status.Ingress = "external"
	status.printAccess(&out, "host", release)
	status.Ingress = "loopback"
	release.Manifest = "broken"
	status.printAccess(&out, "host", release)
	if out.Len() != 0 {
		t.Fatal(out.String())
	}
}
