package deploy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"goforj.dev/console"
	"goforj.dev/internal/descriptor"
	"goforj.dev/internal/testkit"
	"goforj.dev/project"
)

// TestDeploymentDomain excludes Caddyfile syntax and address literals from the routing input.
func TestDeploymentDomain(t *testing.T) {
	for _, value := range []string{"localhost", "foo..example", ".example", "-foo.example", "api.example:443", "https://api.example", "127.0.0.1", "*.example", "example.com\n}", strings.Repeat("a", 64) + ".com", strings.Repeat("abc.", 64) + "com"} {
		if _, err := deploymentDomain(value); !errors.Is(err, errDomain) || !strings.Contains(err.Error(), "without a scheme, port or path") {
			t.Errorf("expected safe hostname guidance for %q, got %v", value, err)
		}
	}
	for raw, want := range map[string]string{"": "", "Billing-API.example.COM.": "billing-api.example.com"} {
		if got, err := deploymentDomain(raw); err != nil || got != want {
			t.Fatalf("domain %q, %v", got, err)
		}
	}
}

// TestDeploymentRoute keeps siblings and their databases off the proxy bridge.
func TestDeploymentRoute(t *testing.T) {
	t.Chdir(t.TempDir())
	stack := newDeploymentStack("shop-production")
	if err := stack.route("shop.example.com"); err == nil {
		t.Fatal("accepted a missing web App")
	}
	if err := stack.route(""); err != nil || stack.Networks != nil {
		t.Fatal("private stack requires a proxy")
	}
	cfg := &project.Config{Render: project.RenderConfig{Components: project.Components{CLI: true, WebAPI: true, DatabaseSQLite: true}}}
	for _, app := range descriptor.Apps(cfg, []project.App{project.DefaultApp(), project.AppForName("admin")}) {
		stack.addApp(app, cfg.Render.Components)
		stack.setImage(app.Name, "./image", "amd64")
	}
	if err := stack.route("shop.example.com"); err != nil {
		t.Fatal(err)
	}
	for service, spec := range stack.Services {
		if (service == "app") != (spec["networks"] != nil) {
			t.Fatalf("wrong ingress membership for %s", service)
		}
	}
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := stack.bindSource("ops@server"); err != nil {
		t.Fatal(err)
	}
	target, err := deploymentDestination()
	if err != nil || target.Domain != "shop.example.com" {
		t.Fatalf("missing saved domain: %v", err)
	}
}

// TestDeploymentExternalIngress checks that changing ingress never changes credentials or worker visibility.
func TestDeploymentExternalIngress(t *testing.T) {
	stack := newDeploymentStack("shop-production")
	cfg := &project.Config{Render: project.RenderConfig{Components: project.Components{CLI: true, WebAPI: true, DatabaseSQLite: true}}, Apps: map[string]project.AppConfig{"worker": {Components: project.Components{Jobs: true}}}}
	for _, app := range descriptor.Apps(cfg, []project.App{project.DefaultApp(), project.AppForName("worker")}) {
		stack.addApp(app, descriptor.AppComponents(cfg, app.Name))
		stack.setImage(app.Name, "./build", "amd64")
	}
	stack.configureIngress("external")
	for name, service := range stack.Services {
		if service["ports"] != nil || service["env_file"] == nil {
			t.Fatalf("unexpected port or credential change for %s", name)
		}
		if (name == "app") != (service["expose"] != nil) {
			t.Fatalf("unexpected endpoint for %s", name)
		}
	}
	if stack.Roles["app"].InternalPort != "3000" {
		t.Fatal("missing internal port")
	}
}

// TestProxyRoutePublication checks the actual route file and preserves ownership across failed reloads.
func TestProxyRoutePublication(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the proxy runs a POSIX shell")
	}
	t.Chdir(t.TempDir())
	if err := os.Mkdir("routes", 0700); err != nil {
		t.Fatal(err)
	}
	script := `flock() { :; }
caddy() { test "$REJECT" != "true"; }
` + strings.ReplaceAll(proxyUpdate, "/data/", "./")
	publish := func(project, domain string) error {
		cmd := exec.Command("sh", "-ec", script, "route", project, domain, "3000", "publish")
		return cmd.Run()
	}
	t.Setenv("REJECT", "")
	if err := publish("shop", "shop.example.com"); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		data, err := os.ReadFile("routes/shop.caddy")
		if err != nil || !strings.HasPrefix(string(data), "shop.example.com {\n") || !strings.Contains(string(data), "reverse_proxy shop-web:3000 {") || !strings.Contains(string(data), "keepalive_idle_conns_per_host 128") {
			t.Fatalf("unexpected route %s, %v", data, err)
		}
	}
	check()
	if err := publish("other", "shop.example.com"); err == nil {
		t.Fatal("a different Project claimed an existing domain")
	}
	t.Setenv("REJECT", "true")
	if err := publish("shop", "new.example.com"); err == nil {
		t.Fatal("accepted a failed reload")
	}
	check()
}

// TestProxySelection covers fresh hosts, existing managed proxies and ambiguous ownership.
func TestProxySelection(t *testing.T) {
	for _, tc := range []struct {
		raw      string
		expected sharedProxy
	}{
		{"", sharedProxy{}},
		{"running forj-ingress go-v1", sharedProxy{name: proxyContainer, owner: "go-v1", running: true}},
		{"running forj-ingress go-v1 pooled", sharedProxy{name: proxyContainer, owner: "go-v1", running: true, pooled: true}},
		{"forj-ingress nginx-v1", sharedProxy{name: proxyContainer, owner: "nginx-v1"}},
		{"forj-proxy v1", sharedProxy{name: legacyProxyContainer, owner: "v1"}},
	} {
		got, err := selectProxy(tc.raw)
		if err != nil || got != tc.expected {
			t.Fatalf("select %q: %+v %v", tc.raw, got, err)
		}
	}
	for _, bad := range []string{"forj-ingress", "forj-proxy nginx-v1", "forj-ingress nginx-v1 pooled", "forj-ingress go-v1 unknown", "forj-ingress nginx-v1\nforj-proxy v1"} {
		if _, err := selectProxy(bad); err == nil {
			t.Fatal(bad)
		}
	}
}

// TestLegacyIngressWarning confines the reload warning to managed NGINX installations.
func TestLegacyIngressWarning(t *testing.T) {
	var out strings.Builder
	original := deploymentProgress
	t.Cleanup(func() { deploymentProgress = original })
	deploymentProgress = console.New(console.Config{Stdout: &out, Stderr: &out})
	for _, owner := range []string{"go-v1", "v1"} {
		warnNGINX(owner)
	}
	if out.Len() != 0 {
		t.Fatalf("unexpected warning for Go or Caddy: %s", out.String())
	}
	warnNGINX("nginx-v1")
	if !strings.Contains(out.String(), "any App") || !strings.Contains(out.String(), "maintenance") {
		t.Fatalf("missing host-wide migration warning: %s", out.String())
	}
}

// TestUnrouteBinding preserves operator selection when withdrawing a public hostname.
func TestUnrouteBinding(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile(".goforj.yml", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	cmd := UnrouteCmd{}
	if err := cmd.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "no managed domain") {
		t.Fatal(err)
	}
	stack := newDeploymentStack("demo-production")
	stack.Domain = "demo.example.com"
	for _, mode := range []string{"native", "pooled"} {
		stack.Ingress = mode
		if err := stack.bindSource("user@host"); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "differs") {
			t.Fatal(err)
		}
		if err := forgetDomain(); err != nil {
			t.Fatal(err)
		}
		dest, err := deploymentDestination()
		if err != nil || dest.Project != stack.Name || dest.Host != "user@host" || dest.Domain != "" || dest.Ingress != "" {
			t.Fatal(dest, err)
		}
	}
}

// TestUnrouteOwnership keeps a withdrawn domain out of repeat deploys while old requests drain.
func TestUnrouteOwnership(t *testing.T) {
	t.Setenv("DOCKER_CONTEXT", "fixture")
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	const docker = `#!/bin/sh
echo "$*" >> calls
[ "$1" != "$FAIL" ] || exit 9
case "$1 $2" in
"info --format") echo "$DAEMON" ;;
"volume create") echo "${4#*=}" > owner ;;
"volume inspect") read -r value < owner; echo "$value" ;;
"volume rm") /bin/rm owner ;;
"container inspect") echo "$OWNER" ;;
"ps -a") case "$*" in *name=*) echo "running forj-ingress $OWNER" ;; esac ;;
"ps --no-trunc") echo "$NETWORK" ;;
"exec forj-ingress")
  case "$3 $4" in
  "ingress list")
    case "$FAIL" in
    handoff) echo '[{"project":"demo-production","domain":"demo.example.com","upstream":"demo-production-handoff:3000"}]' ;;
    changed) echo '[{"project":"demo-production","domain":"another.example.com","upstream":"demo-production-web:3000"}]' ;;
    retry) echo '[]' ;;
    *) echo '[{"project":"demo-production","domain":"demo.example.com","upstream":"demo-production-web:3000"}]' ;;
    esac ;;
  "ingress remove")
    if [ "$FAIL" = write ]; then /bin/mv deploy/production.yml saved.yml; fi
    [ "$FAIL" != remove ] && [ "$*" = "exec forj-ingress ingress remove --project demo-production --domain demo.example.com" ] ;;
  "ingress drain") [ "$FAIL" != drain ] && [ "$OWNER $5 $6" = "go-v1 --domain demo.example.com" ] ;;
  "sh -ec") [ "$FAIL" != drain ] && [ "$OWNER" = nginx-v1 ] ;;
  *) exit 12 ;;
  esac ;;
"inspect -f") echo "$NETWORK" ;;
"network disconnect") [ "$*" = "network disconnect demo-production-ingress forj-ingress" ] ;;
*) exit 10 ;;
esac`
	for _, tc := range []struct{ fail, daemon, owner, network, want string }{
		{"info", "host", "nginx-v1", "", "Check docker context show and docker info"},
		{"", "other", "nginx-v1", "", "daemon differs"},
		{"", "host", "other", "", "requires a managed"},
		{"container", "host", "", "", "requires a managed"},
		{"exec", "host", "nginx-v1", "", "proxy exec"},
		{"remove", "host", "go-v1", "", "proxy exec"},
		{"write", "host", "go-v1", "", "Retry forj deploy:unroute before deploying again"},
		{"handoff", "host", "go-v1", "", "finish any interrupted deployment"},
		{"changed", "host", "go-v1", "", "differs from the saved main service"},
		{"drain", "host", "go-v1", "demo-production-ingress", "retry forj deploy:unroute"},
		{"drain", "host", "nginx-v1", "demo-production-ingress", "retry forj deploy:unroute"},
		{"retry", "host", "go-v1", "demo-production-ingress", ""},
		{"inspect", "host", "nginx-v1", "", "proxy inspect"},
		{"network", "host", "nginx-v1", "demo-production-ingress", "proxy network"},
		{"", "host", "nginx-v1", "other-ingress", ""},
		{"", "host", "go-v1", "other-ingress", ""},
		{"", "host", "nginx-v1", "demo-production-ingress", ""},
	} {
		t.Run(tc.fail+tc.want, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			t.Setenv("PATH", dir)
			t.Setenv("FAIL", tc.fail)
			t.Setenv("DAEMON", tc.daemon)
			t.Setenv("OWNER", tc.owner)
			t.Setenv("NETWORK", tc.network)
			for path, data := range map[string]string{"docker": docker, ".goforj.yml": ""} {
				if err := os.WriteFile(path, []byte(data), 0700); err != nil {
					t.Fatal(err)
				}
			}
			for _, path := range []string{deploymentDir, "_data/forj"} {
				if err := os.MkdirAll(path, 0700); err != nil {
					t.Fatal(err)
				}
			}
			stack := newDeploymentStack("demo-production")
			stack.Domain = "demo.example.com"
			if err := stack.bindSource(""); err != nil {
				t.Fatal(err)
			}
			if err := (deploymentHistory{}).record(deploymentRelease{Project: stack.Name, Domain: stack.Domain, Daemon: "host"}); err != nil {
				t.Fatal(err)
			}
			err := (&UnrouteCmd{}).Run(t.Context())
			if (err != nil) != (tc.want != "") || err != nil && !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
			if tc.fail == "write" {
				if err := os.Rename("saved.yml", deploymentDir+".yml"); err != nil {
					t.Fatal(err)
				}
			}
			dest, err := deploymentDestination()
			withdrawn := tc.want == "" || tc.fail == "drain" || tc.fail == "inspect" || tc.fail == "network"
			if err != nil || (dest.Domain == "") != withdrawn {
				t.Fatal(dest, err)
			}
			calls, err := os.ReadFile("calls")
			log := string(calls)
			disconnect := strings.Index(log, "network disconnect")
			if err != nil || (disconnect >= 0) != (tc.network == "demo-production-ingress" && tc.fail != "drain") {
				t.Fatalf("unexpected Docker commands %s, %v", calls, err)
			}
			remove := strings.Index(log, "ingress remove")
			if (tc.fail == "handoff" || tc.fail == "changed") && remove >= 0 {
				t.Fatalf("removed a different route: %s", log)
			}
			if disconnect >= 0 {
				drain := strings.Index(log, "ingress drain")
				if tc.owner == "nginx-v1" {
					drain = strings.Index(log, "sh -ec")
				}
				if remove < 0 || drain <= remove || disconnect <= drain {
					t.Fatalf("expected route removal and drain before disconnect: %s", log)
				}
			}
			if _, err := os.Stat("owner"); !os.IsNotExist(err) {
				t.Fatal("lock remains")
			}
			if tc.fail != "drain" {
				return
			}
			t.Setenv("FAIL", "retry")
			status := testkit.CaptureStdout(t, func() {
				if err := (&StatusCmd{}).Run(t.Context()); err != nil {
					t.Fatal(err)
				}
			})
			if !strings.Contains(status, "forj deploy:unroute") || strings.Contains(status, "Repair   forj deploy") {
				t.Fatalf("unsafe recovery after withdrawal: %s", status)
			}
			t.Setenv("FAIL", "reappeared")
			active := deploymentRelease{Project: stack.Name, Domain: stack.Domain}
			live := deploymentStatus{Project: stack.Name, LiveState: "current"}
			if err := live.inspectUnboundRoute(t.Context(), nil, active); err != nil || live.Domain != stack.Domain || live.routeHint != "" {
				t.Fatalf("status should show the newly registered route: %+v, %v", live, err)
			}
			if err := (&UnrouteCmd{}).Run(t.Context()); err == nil || !strings.Contains(err.Error(), "differs") {
				t.Fatalf("accepted a new route during cleanup: %v", err)
			}
			t.Setenv("FAIL", "retry")
			if err := (&UnrouteCmd{}).Run(t.Context()); err != nil {
				t.Fatal(err)
			}
			calls, err = os.ReadFile("calls")
			if err != nil || strings.Count(string(calls), "ingress remove") != 1 || strings.Count(string(calls), "network disconnect") != 1 {
				t.Fatalf("retry must finish disconnection without another removal: %s, %v", calls, err)
			}
		})
	}
}

// TestDeploymentProxyPreflight keeps rejected domains from allocating or attaching a Project network.
func TestDeploymentProxyPreflight(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	const script = `#!/bin/sh
echo "$1 $2" >> calls
case "$1 $2" in
"ps -a")
 case "$MODE" in
 stopped|start-error) echo "forj-ingress nginx-v1" ;;
 *) echo "running forj-ingress nginx-v1" ;;
 esac ;;
"start forj-ingress") test "$MODE" != start-error ;;
"exec forj-ingress")
 case "$4" in
 health) exit 0 ;;
 list) echo '[]' ;;
 check) if [ "$MODE" = conflict ]; then echo 'already routed' >&2; exit 1; fi ;;
 *) exit 3 ;;
 esac ;;
"network inspect")
 case "$MODE" in
 new|create-error) exit 1 ;;
 foreign) echo 'forj-ingress |other' ;;
 malformed) echo 'shop-production' ;;
 connected|stopped) echo 'shop-production-app-1 forj-ingress |shop-production' ;;
 *) echo 'forj-ingress-other |shop-production' ;;
 esac ;;
"network create") test "$MODE" != create-error ;;
"network connect") test "$MODE" != connect-error ;;
*) exit 4 ;;
esac`
	for _, tc := range []struct{ mode, want, network string }{
		{"conflict", "already routed", ""},
		{"foreign", "another deployment", "network inspect"},
		{"malformed", "another deployment", "network inspect"},
		{"new", "", "network inspect\nnetwork create\nnetwork connect"},
		{"disconnected", "", "network inspect\nnetwork connect"},
		{"connected", "", "network inspect"},
		{"stopped", "", "network inspect"},
		{"start-error", "proxy start", ""},
		{"create-error", "proxy network", "network inspect\nnetwork create"},
		{"connect-error", "proxy network", "network inspect\nnetwork connect"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			t.Setenv("PATH", dir)
			t.Setenv("MODE", tc.mode)
			if err := os.WriteFile("docker", []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			stack := handoffStack()
			stack.Name = "shop-production"
			err := stack.prepareProxy(t.Context(), nil, "amd64")
			if (err == nil) != (tc.want == "") || err != nil && !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q: %v", tc.want, err)
			}
			if err == nil && stack.probeNGINX != (tc.mode == "stopped" || tc.mode == "disconnected") {
				t.Errorf("unexpected NGINX recovery check for %s", tc.mode)
			}
			calls, err := os.ReadFile("calls")
			want := "ps -a\n"
			if tc.mode == "stopped" || tc.mode == "start-error" {
				want += "start forj-ingress\n"
			}
			if tc.mode != "start-error" {
				want += strings.Repeat("exec forj-ingress\n", 3) + tc.network
			}
			if err != nil || strings.TrimSpace(string(calls)) != strings.TrimSpace(want) {
				t.Fatalf("calls %s: %v", calls, err)
			}
		})
	}
}

// TestProxyHealthWait covers readiness retries without spending wall time on startup deadlines.
func TestProxyHealthWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cause := errors.New("ingress is starting")
		start := time.Now()
		calls := 0
		err := waitProxyHealth(t.Context(), func(context.Context) error {
			calls++
			if calls < 3 {
				return cause
			}
			return nil
		})
		if err != nil || calls != 3 || time.Since(start) != 400*time.Millisecond {
			t.Fatalf("readiness retry: calls=%d, elapsed=%s, error=%v", calls, time.Since(start), err)
		}

		start = time.Now()
		err = waitProxyHealth(t.Context(), func(ctx context.Context) error {
			<-ctx.Done()
			return cause
		})
		if !errors.Is(err, cause) || !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != 10*time.Second {
			t.Fatalf("in-flight readiness deadline: elapsed=%s, error=%v", time.Since(start), err)
		}

		start = time.Now()
		err = waitProxyHealth(t.Context(), func(context.Context) error { return cause })
		if !errors.Is(err, cause) || !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != 10*time.Second {
			t.Fatalf("retry readiness deadline: elapsed=%s, error=%v", time.Since(start), err)
		}

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		calls = 0
		start = time.Now()
		done := make(chan error, 1)
		go func() {
			done <- waitProxyHealth(ctx, func(context.Context) error {
				calls++
				return cause
			})
		}()
		synctest.Wait()
		cancel()
		err = <-done
		if !errors.Is(err, cause) || !errors.Is(err, context.Canceled) || calls != 1 || time.Since(start) != 0 {
			t.Fatalf("cancel retry wait: calls=%d, elapsed=%s, error=%v", calls, time.Since(start), err)
		}
	})
}

// TestDeploymentProxyHealthCancellation checks that readiness cancellation reaches the Docker process.
func TestDeploymentProxyHealthCancellation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	const script = `#!/bin/sh
case "$1 $2" in
"ps -a") echo 'running forj-ingress go-v1' ;;
"exec forj-ingress")
  test "$3 $4" = 'ingress health' || exit 2
  : > probing
  exec /bin/sleep 30 ;;
*) exit 3 ;;
esac`
	if err := os.WriteFile("docker", []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	stack := handoffStack()
	start := time.Now()
	err := stack.prepareProxy(ctx, nil, "amd64")
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "ingress did not start") ||
		!strings.Contains(err.Error(), "docker logs --tail 50 forj-ingress on the Docker host") || time.Since(start) > 2*time.Second {
		t.Fatalf("Docker readiness cancellation: elapsed=%s, error=%v", time.Since(start), err)
	}
	if _, err := os.Stat("probing"); err != nil {
		t.Fatalf("Docker health probe did not start: %v", err)
	}
}

// TestConcurrentProxyWait keeps Docker failures bounded and preserves cancellation during a name race.
func TestConcurrentProxyWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cause := errors.New("Docker could not create ingress")
		empty := func() (sharedProxy, error) { return sharedProxy{}, nil }
		start := time.Now()
		if _, err := concurrentProxy(t.Context(), empty, cause, false); err != cause || time.Since(start) != 0 {
			t.Fatalf("a port conflict should return immediately: %v", err)
		}
		if _, err := concurrentProxy(t.Context(), empty, cause, true); err != cause || time.Since(start) != 3100*time.Millisecond {
			t.Fatalf("name reservation did not time out: %v", err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		_, err := concurrentProxy(ctx, empty, cause, true)
		if !errors.Is(err, cause) || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("lost launch error or cancellation: %v", err)
		}
	})
}

// TestDeploymentConcurrentIngress exercises the two points at which another Project can win host bootstrap.
func TestDeploymentConcurrentIngress(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	const docker = `#!/bin/sh
echo "$1 $2" >> calls
case "$1 $2" in
 "ps -a")
   if test -e checked; then
     test "$MODE" != unavailable || exit 2
     if test "$MODE" = reserved && ! test -e listed; then : > listed; exit 0; fi
     echo "$WINNER"
   fi
   : > checked;;
 "ps --no-trunc")
   if test "$MODE" = port; then echo "$ID|||"; fi;;
 "container inspect") echo '{"80/tcp":[{"HostIp":"0.0.0.0","HostPort":"80"}]}';;
 "image inspect") echo "go-v1 sha256:$ID";;
 "run -d") echo "name already in use" >&2; exit 3;;
 "exec forj-ingress")
   echo "$4" >> operations
   if test "$4" = list; then echo '[]'; fi
   if test "$MODE" = starting && ! test -e pending; then : > pending; exit 4; fi;;
 "network inspect") echo 'forj-ingress |shop-production';;
 *) exit 5;;
esac`
	for _, tc := range []struct{ mode, winner, want string }{
		{"name", "running forj-ingress go-v1", ""},
		{"reserved", "running forj-ingress go-v1", ""},
		{"port", "running forj-ingress go-v1", ""},
		{"starting", "forj-ingress go-v1", ""},
		{"unowned", "running forj-ingress other", "expected one GoForj-managed proxy"},
		{"incompatible", "running forj-ingress nginx-v1", "cannot replace"},
		{"legacy", "running forj-proxy v1", "name already in use"},
		{"unavailable", "", "name already in use"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			t.Setenv("PATH", dir)
			t.Setenv("FORJ_INGRESS_IMAGE", "local-preview")
			t.Setenv("ID", strings.Repeat("a", 64))
			t.Setenv("MODE", tc.mode)
			t.Setenv("WINNER", tc.winner)
			if err := os.WriteFile("docker", []byte(docker), 0700); err != nil {
				t.Fatal(err)
			}
			stack := handoffStack()
			stack.Name, stack.Ingress = "shop-production", "native"
			err := stack.prepareProxy(t.Context(), nil, "amd64")
			if (err != nil) != (tc.want != "") || err != nil && !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
			raw, err := os.ReadFile("calls")
			calls := string(raw)
			lookups := 2
			if tc.mode == "reserved" {
				lookups = 3
			}
			if err != nil || strings.Count(calls, "ps -a\n") != lookups || strings.Contains(calls, "start ") {
				t.Fatalf("unexpected bootstrap commands: %s (%v)", calls, err)
			}
			if tc.mode == "port" && strings.Contains(calls, "image inspect") {
				t.Fatal("attempted installation after observing a port conflict")
			}
			if tc.want != "" {
				if strings.Contains(calls, "exec ") || strings.Contains(calls, "network ") {
					t.Fatalf("touched another proxy: %s", calls)
				}
				return
			}
			operations, err := os.ReadFile("operations")
			if err != nil || !stack.nativeProxy || !strings.HasSuffix(string(operations), "health\nlist\ncheck\n") {
				t.Fatalf("missing incumbent health or route check: %s (%v)", operations, err)
			}
		})
	}
}

// TestDeploymentNativeBootstrap checks the verified build path without Docker, a registry or public ports.
func TestDeploymentNativeBootstrap(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	const goTool = `#!/bin/sh
case "$*" in
 "mod download -json $MODULE")
   test "$MODE" = checksum && SUM=wrong
   test "$MODE" = root-missing && SOURCE="$SOURCE/missing";;
 "mod download -json $POOLED")
   test "$TARGET" = pooled || exit 2
   SOURCE=$EXTRA SUM=$POOLSUM MODSUM=$POOLMODSUM
   test "$MODE" = pooled-checksum && SUM=wrong
   test "$MODE" = pooled-modsum && MODSUM=wrong
   test "$MODE" = pooled-missing && SOURCE="$SOURCE/missing";;
 *) exit 2;;
esac
echo "{\"Dir\":\"$SOURCE\",\"Sum\":\"$SUM\",\"GoModSum\":\"$MODSUM\"}"
`
	const docker = `#!/bin/sh
test "$1 $2" = "--host ssh://ops@lab" || exit 3
shift 2
case "$1 $2" in
 "ps -a") echo "$EXISTING";;
 "ps --no-trunc")
   case "$*" in *"publish=80/tcp --filter publish=443/tcp") ;; *) exit 7;; esac
   if test "$MODE" = conflict; then echo "${ID#sha256:}|||"; fi;;
 "container inspect") echo '{"8443/tcp":[{"HostIp":"0.0.0.0","HostPort":"443"}]}';;
 "build --target")
   test "$3 $4 $5 $6" = "$TARGET --platform linux/arm64 --iidfile" || exit 4
   if test "$TARGET" = pooled; then
     test "$8" != "$SOURCE" && test -f "$8/pooled.work" && test -f "$8/pooled/go.mod" || exit 4
   else
     test "$8" = "$SOURCE" || exit 4
   fi
   echo "$7" > built
   case "$MODE" in
    failed) exit 1;;
    missing) exit 0;;
    invalid) echo sha256:abc > "$7";;
    *) echo "$ID" > "$7";;
   esac;;
 "image inspect")
   test "$6" = "$ID" || exit 5
   echo "go-v1 $ID";;
 "run -d") echo "$*" > run;;
 "start forj-ingress"|"exec forj-ingress") if test "$4" = list; then echo '[]'; fi ;;
 "network inspect") echo 'forj-ingress |shop-production';;
 *) exit 6;;
esac`
	for _, tc := range []struct{ target, mode, existing, want string }{
		{"", "build", "", ""},
		{"loopback", "build", "", ""},
		{"", "checksum", "", "checksum"},
		{"", "failed", "", "build native"},
		{"", "reuse", "running forj-ingress go-v1", ""},
		{"", "reuse-pooled", "running forj-ingress go-v1 pooled", ""},
		{"native", "build", "", ""},
		{"native", "reuse", "running forj-ingress go-v1", ""},
		{"native", "restart", "forj-ingress go-v1", ""},
		{"native", "nginx", "running forj-ingress nginx-v1", "cannot replace"},
		{"native", "caddy", "forj-proxy v1", "cannot replace"},
		{"native", "conflict", "", "use --ingress external without --domain"},
		{"native", "checksum", "", "checksum"},
		{"native", "failed", "", "build native"},
		{"native", "missing", "", "read native"},
		{"native", "invalid", "", "invalid native"},
		{"native", "other", "running forj-ingress go-v1 pooled", "--ingress native cannot replace"},
		{"pooled", "build", "", ""},
		{"pooled", "reuse", "running forj-ingress go-v1 pooled", ""},
		{"pooled", "restart", "forj-ingress go-v1 pooled", ""},
		{"pooled", "other", "running forj-ingress go-v1", "--ingress pooled cannot replace"},
		{"pooled", "nginx", "running forj-ingress nginx-v1", "--ingress pooled cannot replace"},
		{"pooled", "pooled-checksum", "", "checksum"},
		{"pooled", "pooled-modsum", "", "checksum"},
		{"pooled", "root-missing", "", "stage ingress source"},
		{"pooled", "pooled-missing", "", "stage pooled ingress module"},
		{"pooled", "failed", "", "build pooled"},
	} {
		t.Run(tc.target+"/"+tc.mode, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			t.Setenv("PATH", dir)
			t.Setenv("FORJ_INGRESS_IMAGE", "")
			t.Setenv("MODULE", nativeIngress.path+"@"+nativeIngress.version)
			t.Setenv("SUM", nativeIngress.sum)
			t.Setenv("MODSUM", nativeIngress.modSum)
			t.Setenv("POOLED", pooledIngress.path+"@"+pooledIngress.version)
			t.Setenv("POOLSUM", pooledIngress.sum)
			t.Setenv("POOLMODSUM", pooledIngress.modSum)
			target := tc.target
			if target == "" || target == "loopback" {
				target = "native"
			}
			t.Setenv("TARGET", target)
			for key, filename := range map[string]string{"SOURCE": "pooled.work", "EXTRA": "go.mod"} {
				source := t.TempDir()
				if err := os.WriteFile(filepath.Join(source, filename), nil, 0400); err != nil {
					t.Fatal(err)
				}
				t.Setenv(key, source)
			}
			t.Setenv("MODE", tc.mode)
			t.Setenv("EXISTING", tc.existing)
			id := "sha256:" + strings.Repeat("b", 64)
			t.Setenv("ID", id)
			for name, script := range map[string]string{"go": goTool, "docker": docker} {
				if err := os.WriteFile(name, []byte(script), 0700); err != nil {
					t.Fatal(err)
				}
			}
			stack := handoffStack()
			stack.Name, stack.Ingress = "shop-production", tc.target
			err := stack.prepareProxy(t.Context(), []string{"--host", "ssh://ops@lab"}, "arm64")
			if (err == nil) != (tc.want == "") || err != nil && !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
			if tc.mode == "reuse-pooled" {
				target = "pooled"
			}
			if err == nil && (!stack.nativeProxy || stack.proxyEngine != target || stack.Ingress != tc.target) {
				t.Fatalf("requested %q, got engine %q with saved mode %q", tc.target, stack.proxyEngine, stack.Ingress)
			}
			built, err := os.ReadFile("built")
			switch tc.mode {
			case "build", "failed", "missing", "invalid":
				if err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(filepath.Dir(strings.TrimSpace(string(built)))); !os.IsNotExist(err) {
					t.Fatal("temporary image ID leaked")
				}
			default:
				if !os.IsNotExist(err) {
					t.Fatal("built an unexpected image")
				}
			}
			data, err := os.ReadFile("run")
			if tc.mode == "build" {
				if err != nil || !strings.HasSuffix(string(data), " "+id+"\n") || !strings.Contains(string(data), "--pull=never") ||
					!strings.Contains(string(data), "--label dev.goforj.proxy=go-v1") || !strings.Contains(string(data), "--stop-timeout 35") ||
					strings.Contains(string(data), "--label dev.goforj.ingress.variant=pooled") != (tc.target == "pooled") {
					t.Fatalf("run: %s, %v", data, err)
				}
			} else if !os.IsNotExist(err) {
				t.Fatal("unexpected new proxy")
			}
		})
	}
}

// TestSharedProxyHostConfig mounts operator TLS files only for managed Go ingress on the selected daemon.
func TestSharedProxyHostConfig(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	for _, host := range []string{"", "ssh://ops@lab"} {
		for _, owner := range []string{"go-v1", "nginx-v1", "v1"} {
			for _, pooled := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/%t", host, owner, pooled), func(t *testing.T) {
					dir := t.TempDir()
					t.Chdir(dir)
					t.Setenv("PATH", dir)
					t.Setenv("CLOUDFLARE_API_TOKEN", "host-secret-must-not-be-forwarded")
					if err := os.WriteFile("docker", []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > args\n"), 0700); err != nil {
						t.Fatal(err)
					}
					var args []string
					if host != "" {
						args = []string{"--host", host}
					}
					p := sharedProxy{name: proxyContainer, owner: owner, pooled: pooled}
					if err := p.launch(t.Context(), args, "test-image"); err != nil {
						t.Fatal(err)
					}
					data, err := os.ReadFile("args")
					if err != nil {
						t.Fatal(err)
					}
					raw := string(data)
					mounts := 0
					if owner == "go-v1" {
						mounts = 2
					}
					if strings.Count(raw, "/etc/forj") != mounts ||
						strings.Contains(raw, "-v\n/etc/forj:/etc/forj:ro\n") != (owner == "go-v1") ||
						strings.Contains(raw, "host-secret") || strings.Contains(raw, "CLOUDFLARE_API_TOKEN") ||
						host != "" && !strings.HasPrefix(raw, "--host\n"+host+"\nrun\n") {
						t.Fatalf("unexpected launch arguments: %s", raw)
					}
				})
			}
		}
	}
}

// TestNativeIngressImage ensures a local image cannot replace a running proxy or trigger a registry pull.
func TestNativeIngressImage(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	const script = `#!/bin/sh
case "$1 $2" in
 "ps -a") echo "$EXISTING";;
 "ps --no-trunc") ;;
 "image inspect") [ "$IMAGE" != missing ] || exit 1; echo "$IMAGE sha256:$DIGEST";;
 "run -d") echo "$*" > run;;
 "start forj-ingress"|"exec forj-ingress") if test "$4" = list; then echo '[]'; fi ;;
 "network inspect") echo 'forj-ingress |shop-production';;
 *) exit 3;;
esac`
	for _, tc := range []struct{ existing, image, want string }{
		{"", "go-v1", ""}, {"", "missing", "load the native"}, {"", "other", "requires a GoForj"},
		{"forj-ingress nginx-v1", "go-v1", "cannot replace"}, {"forj-ingress go-v1", "go-v1", ""}, {"running forj-ingress go-v1", "go-v1", ""},
	} {
		t.Run(tc.existing+tc.image, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			t.Setenv("PATH", dir)
			t.Setenv("FORJ_INGRESS_IMAGE", "forj-ingress:go")
			t.Setenv("DIGEST", strings.Repeat("a", 64))
			t.Setenv("IMAGE", tc.image)
			t.Setenv("EXISTING", tc.existing)
			if err := os.WriteFile("docker", []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			stack := handoffStack()
			stack.Name = "shop-production"
			err := stack.prepareProxy(t.Context(), nil, "amd64")
			if (err == nil) != (tc.want == "") || err != nil && !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %s: %v", tc.want, err)
			}
			if err == nil && !stack.nativeProxy {
				t.Fatal("missing native drain selection")
			}
			data, err := os.ReadFile("run")
			if tc.want != "" || tc.existing != "" {
				if !os.IsNotExist(err) {
					t.Fatal("unexpected new container")
				}
				return
			}
			if err != nil || !strings.Contains(string(data), "--pull=never") || !strings.Contains(string(data), "--stop-timeout 35") || !strings.Contains(string(data), "dev.goforj.proxy=go-v1") || !strings.HasSuffix(string(data), " sha256:"+strings.Repeat("a", 64)+"\n") {
				t.Fatalf("run: %s %v", data, err)
			}
		})
	}
}
