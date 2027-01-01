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
	"goforj.dev/internal/deploy/targets"
	"goforj.dev/internal/descriptor"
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
		stack.addApp(app, cfg.Render.Components, nil)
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
	if stack.Domain != "shop.example.com" {
		t.Fatal("missing planned domain")
	}
}

// TestDeploymentRouteDNSBoundary keeps even the longest Compose project routable.
func TestDeploymentRouteDNSBoundary(t *testing.T) {
	for _, size := range []int{59, 60, 128} {
		stack := handoffStack()
		stack.Name = strings.Repeat("x", size)
		if err := stack.route("shop.example.com"); err != nil {
			t.Fatal(err)
		}
		aliases := stack.Services["app"]["networks"].(map[string]any)["ingress"].(map[string]any)["aliases"].([]string)
		if len(aliases) != 1 || aliases[0] != webAlias(stack.Name) || !dnsLabel.MatchString(aliases[0]) || (aliases[0] == stack.Name+"-web") != (size <= 59) {
			t.Fatalf("invalid web alias for %d characters: %q", size, aliases)
		}
		if aliases[0] == webAlias(stack.Name[:size-1]+"y") {
			t.Fatalf("Projects with a shared prefix reused %q", aliases[0])
		}
	}
}

// TestRoutePublicationAlias checks that both proxy commands target the alias registered on the App network.
func TestRoutePublicationAlias(t *testing.T) {
	fakeHost(t, `"exec forj-proxy"|"exec forj-ingress") printf '%s\n' "$@" >route-args;;`)
	stack := handoffStack()
	stack.Name = strings.Repeat("x", 60)
	if err := stack.route(stack.Domain); err != nil {
		t.Fatal(err)
	}
	aliases := stack.Services["app"]["networks"].(map[string]any)["ingress"].(map[string]any)["aliases"].([]string)
	for _, legacy := range []bool{true, false} {
		stack.legacyProxy = legacy
		if err := stack.proxyRoute(t.Context(), nil, "publish"); err != nil {
			t.Fatal(err)
		}
		args, err := os.ReadFile("route-args")
		if err != nil || !strings.Contains(string(args), "\n"+aliases[0]+":3000\n") {
			t.Fatalf("legacy=%v missing the App network alias: %s, %v", legacy, args, err)
		}
	}
}

// TestDeploymentExternalIngress checks that changing ingress never changes credentials or worker visibility.
func TestDeploymentExternalIngress(t *testing.T) {
	stack := newDeploymentStack("shop-production")
	cfg := &project.Config{Render: project.RenderConfig{Components: project.Components{CLI: true, WebAPI: true, DatabaseSQLite: true}}, Apps: map[string]project.AppConfig{"worker": {Components: project.Components{Jobs: true}}}}
	for _, app := range descriptor.Apps(cfg, []project.App{project.DefaultApp(), project.AppForName("worker")}) {
		stack.addApp(app, descriptor.AppComponents(cfg, app.Name), nil)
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
		cmd := exec.Command("sh", "-ec", script, "route", project, domain, webAlias(project)+":3000", "publish")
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
		{"running forj-ingress go-v1 pooled", sharedProxy{name: proxyContainer, owner: "go-v1", running: true}},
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

// TestUnrouteBinding preserves host selection and transport exposure when HTTPS is withdrawn.
func TestUnrouteBinding(t *testing.T) {
	h := &hostDeployment{destination: destination{project: "shop-production", shared: targets.Target{Host: "user@host"}}, record: hostRecord{History: deploymentHistory{Active: deploymentRelease{Project: "shop-production", Domain: "shop.example.com", Ingress: "loopback", Publish: "9000:app:3000/tcp"}}, Withdrawn: true}}
	target := h.pinnedTarget()
	if target.Project != "shop-production" || target.Host != "user@host" || target.Domain != "" || target.Publish != "9000:app:3000/tcp" {
		t.Fatalf("withdrawal changed host selection: %+v", target)
	}
	if h.record.History.Active.Domain != "shop.example.com" {
		t.Fatal("withdrawal lost the domain needed to finish draining")
	}
}

// TestUnrouteOwnership checks withdrawal ownership and recoverable failures using host-backed state.
func TestUnrouteOwnership(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	const docker = `"ps --no-trunc") ;;
"container inspect") test "$FAIL" != container || exit 8; echo "$OWNER" ;;
"ps -a") case "$*" in *name=*) echo "running forj-ingress $OWNER" ;; esac ;;
"exec forj-ingress")
 test "$FAIL" != exec || exit 9
 case "$3 $4" in
 "ingress list")
  case "$FAIL" in
  handoff) echo '[{"project":"shop-production","domain":"shop.example.com","upstream":"shop-production-handoff:3000"}]' ;;
  changed) echo '[{"project":"shop-production","domain":"another.example.com","upstream":"shop-production-web:3000"}]' ;;
  retry) echo '[]' ;;
  *) echo '[{"project":"shop-production","domain":"shop.example.com","upstream":"shop-production-web:3000"}]' ;;
  esac ;;
 "ingress remove") test "$FAIL" != remove && test "$*" = "exec forj-ingress ingress remove --project shop-production --domain shop.example.com" ;;
 "ingress drain") test "$FAIL" != drain && test "$OWNER $5 $6" = "go-v1 --domain shop.example.com" ;;
 "sh -ec") test "$FAIL" != drain && test "$OWNER" = nginx-v1 ;;
 *) exit 12 ;;
 esac ;;
"inspect -f") test "$FAIL" != inspect || exit 9; echo "$NETWORK" ;;
"network disconnect") test "$FAIL" != network && test "$*" = "network disconnect shop-production-ingress forj-ingress" ;;
`
	for _, tc := range []struct {
		fail, owner, network, want string
		withdrawn                  bool
	}{
		{"", "other", "", "requires a managed", false},
		{"container", "go-v1", "", "requires a managed", false},
		{"exec", "go-v1", "", "proxy exec", false},
		{"remove", "go-v1", "", "proxy exec", false},
		{"save", "go-v1", "", "Retry forj deploy:unroute --target production before deploying again", false},
		{"handoff", "go-v1", "", "finish any interrupted deployment", false},
		{"changed", "go-v1", "", "differs from the saved main service", false},
		{"drain", "go-v1", "shop-production-ingress", "retry forj deploy:unroute --target production", true},
		{"drain", "nginx-v1", "shop-production-ingress", "retry forj deploy:unroute --target production", true},
		{"inspect", "go-v1", "", "proxy inspect", true},
		{"network", "go-v1", "shop-production-ingress", "proxy network", true},
		{"", "go-v1", "other-ingress", "", true},
		{"", "nginx-v1", "shop-production-ingress", "", true},
	} {
		t.Run(tc.fail+tc.owner, func(t *testing.T) {
			h := fakeHost(t, docker)
			h.record.History.Active.Domain = "shop.example.com"
			h.record.History.Active.Ingress = "loopback"
			writeFakeHost(t, h)
			t.Setenv("FAIL", tc.fail)
			t.Setenv("OWNER", tc.owner)
			t.Setenv("NETWORK", tc.network)
			if tc.fail == "save" {
				t.Setenv("FORJ_FAKE_SAVE_FAIL", "1")
			}
			cmd := UnrouteCmd{Target: "production", NoInteraction: true}
			err := cmd.Run(t.Context())
			if (err != nil) != (tc.want != "") || err != nil && !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
			_, saved, err := openDeployment(t.Context(), "production")
			if err != nil || saved.record.Withdrawn != tc.withdrawn {
				t.Fatalf("saved withdrawal=%t: %+v, %v", tc.withdrawn, saved, err)
			}
			calls, err := os.ReadFile("docker.log")
			if err != nil {
				t.Fatal(err)
			}
			log := string(calls)
			remove, disconnect := strings.Index(log, "ingress remove"), strings.Index(log, "network disconnect")
			if (tc.fail == "handoff" || tc.fail == "changed") && remove >= 0 {
				t.Fatalf("removed another route: %s", log)
			}
			if disconnect >= 0 {
				drain := strings.Index(log, "ingress drain")
				if tc.owner == "nginx-v1" {
					drain = strings.Index(log, "sh -ec")
				}
				if remove < 0 || drain <= remove || disconnect <= drain {
					t.Fatalf("removal and drain must precede disconnect: %s", log)
				}
			}
			if tc.fail != "drain" {
				return
			}
			t.Setenv("FAIL", "reappeared")
			if err := cmd.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "differs") {
				t.Fatalf("accepted a newly registered route during cleanup: %v", err)
			}
			t.Setenv("FAIL", "retry")
			if err := cmd.Run(t.Context()); err != nil {
				t.Fatal(err)
			}
			calls, err = os.ReadFile("docker.log")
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
			err := stack.prepareProxy(t.Context(), nil, "amd64", "")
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
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stack := handoffStack()
	done := make(chan error, 1)
	go func() { done <- stack.prepareProxy(ctx, nil, "amd64", "") }()
	// Cancel the probe itself, even on a busy runner where Docker discovery
	// takes longer than an arbitrary timeout.
	deadline := time.After(10 * time.Second)
	for {
		if _, err := os.Stat("probing"); err == nil {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("readiness returned before the probe started: %v", err)
		case <-deadline:
			t.Fatal("Docker health probe did not start")
		case <-time.After(10 * time.Millisecond):
		}
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "ingress did not start") ||
			!strings.Contains(err.Error(), "docker logs --tail 50 forj-ingress on the Docker host") {
			t.Fatalf("Docker readiness cancellation: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the Docker health probe outlived cancellation")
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
			err := stack.prepareProxy(t.Context(), nil, "amd64", "")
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
   test "$MODE" = modsum && MODSUM=wrong;;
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
 "build --platform")
   test "$3 $4 $6" = "linux/arm64 --iidfile $SOURCE" || exit 4
   echo "$5" > built
   case "$MODE" in
    failed) exit 1;;
    missing) exit 0;;
    invalid) echo sha256:abc > "$5";;
    *) echo "$ID" > "$5";;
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
		{"", "failed", "", "build GoForj Ingress"},
		{"", "reuse", "running forj-ingress go-v1", ""},
		{"", "reuse-pooled", "running forj-ingress go-v1 pooled", ""},
		{"loopback", "restart", "forj-ingress go-v1", ""},
		{"", "nginx", "running forj-ingress nginx-v1", ""},
		{"", "conflict", "", "use --ingress external without --domain"},
		{"", "modsum", "", "checksum"},
		{"", "missing", "", "read ingress"},
		{"", "invalid", "", "invalid ingress"},
	} {
		t.Run(tc.target+"/"+tc.mode, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			t.Setenv("PATH", dir)
			t.Setenv("FORJ_INGRESS_IMAGE", "")
			t.Setenv("MODULE", nativeIngress.path+"@"+nativeIngress.version)
			t.Setenv("SUM", nativeIngress.sum)
			t.Setenv("MODSUM", nativeIngress.modSum)
			t.Setenv("SOURCE", t.TempDir())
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
			err := stack.prepareProxy(t.Context(), []string{"--host", "ssh://ops@lab"}, "arm64", "")
			if (err == nil) != (tc.want == "") || err != nil && !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
			if err == nil && (stack.nativeProxy != (tc.mode != "nginx") || stack.Ingress != tc.target) {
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
					strings.Contains(string(data), "dev.goforj.ingress.variant") {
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
			t.Run(fmt.Sprintf("%s/%s", host, owner), func(t *testing.T) {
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
				p := sharedProxy{name: proxyContainer, owner: owner}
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
					strings.Contains(raw, "host-secret") || strings.Contains(raw, "CLOUDFLARE_API_TOKEN") || strings.Contains(raw, "ingress.variant") ||
					host != "" && !strings.HasPrefix(raw, "--host\n"+host+"\nrun\n") {
					t.Fatalf("unexpected launch arguments: %s", raw)
				}
			})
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
		{"", "go-v1", ""}, {"", "missing", "load the GoForj Ingress"}, {"", "other", "requires a GoForj"},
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
			err := stack.prepareProxy(t.Context(), nil, "amd64", "")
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
