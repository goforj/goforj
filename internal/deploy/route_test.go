package deploy

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestDeploymentNetworkVisibility separates a healthy certificate from a reachable App network.
func TestDeploymentNetworkVisibility(t *testing.T) {
	endpoints := ingressEndpoints{"proxy": {Name: proxyContainer}, "abcdef": {Name: "custom-web"}}
	for _, tc := range []struct {
		web  []string
		want string
	}{
		{nil, "inactive"},
		{[]string{"other"}, "disconnected"},
		{[]string{"", "abc"}, "connected"},
		{[]string{"proxy"}, "disconnected"},
	} {
		if got := endpoints.routeState(tc.web); got != tc.want {
			t.Fatalf("%v: %s", tc.web, got)
		}
	}
	delete(endpoints, "proxy")
	if endpoints.routeState([]string{"abcdef"}) != "disconnected" || ingressEndpoints(nil).routeState(nil) != "unverified" {
		t.Fatal("an absent proxy should not look connected")
	}
	status := deploymentStatus{Project: "shop", Domain: "shop.example.com", Ingress: "managed", Upstream: "shop-web:3000", RouteState: "disconnected"}
	var out strings.Builder
	status.print(&out, []string{"app"})
	if !strings.Contains(out.String(), "disconnected") || !strings.Contains(out.String(), "Repair   forj deploy") {
		t.Fatal(out.String())
	}
}

// TestPendingWithdrawal keeps a private replacement from losing the domain needed to drain old requests.
func TestPendingWithdrawal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	const docker = `#!/bin/sh
test "$1 $2" = "--host ssh://ops@host" || exit 7
shift 2
test "$*" = 'ps --no-trunc --filter name=^/forj-ingress$ --filter label=dev.goforj.proxy --format {{.Networks}}' || exit 8
test "$NETWORKS" != offline || exit 9
echo "$NETWORKS"`
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(docker), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, before, after, networks string
		pending, fail                 bool
	}{
		{"private", "", "", "offline", false, false},
		{"public", "shop.test", "shop.test", "offline", false, false},
		{"proxy removed", "shop.test", "", "", false, false},
		{"other Project", "shop.test", "", "myshop-ingress,shop-ingress-v2", false, false},
		{"still draining", "shop.test", "", "other-ingress,shop-ingress,bridge", true, false},
		{"Docker unavailable", "shop.test", "", "offline", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("NETWORKS", tc.networks)
			active := deploymentRelease{Project: "shop", Domain: tc.before}
			pending, err := active.pendingWithdrawal(t.Context(), []string{"--host", "ssh://ops@host"}, tc.after)
			if pending != tc.pending || (err != nil) != tc.fail {
				t.Fatalf("pending = %v, err = %v", pending, err)
			}
		})
	}
}

// TestRestoreDrainsPreviousDomain ensures replacement cannot interrupt the last
// requests for a withdrawn route, even when the operator selects a new domain.
func TestRestoreDrainsPreviousDomain(t *testing.T) {
	const docker = `"ps -a") echo "running forj-ingress go-v1" ;;
"exec forj-ingress")
 case "$4" in
 health|check) ;;
 list) echo "$ROUTES" ;;
 drain) test "$FAIL_DRAIN" = no ;;
 *) exit 9 ;;
 esac ;;
"network inspect") echo 'forj-ingress |shop' ;;`
	for _, tc := range []struct {
		name, previous, routes, fail string
		drain                        bool
	}{
		{"first deployment", "", "[]", "no", false},
		{"already serving", "shop.example.com", `[{"project":"shop","domain":"shop.example.com","upstream":"shop-web:3000"}]`, "no", false},
		{"restore", "shop.example.com", "[]", "no", true},
		{"change hostname", "old.example.com", "[]", "no", true},
		{"still serving old requests", "old.example.com", "[]", "yes", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeHost(t, docker)
			t.Setenv("ROUTES", tc.routes)
			t.Setenv("FAIL_DRAIN", tc.fail)
			stack := handoffStack()
			stack.work = &releaseWork{target: "staging"}
			err := stack.prepareProxy(t.Context(), nil, "amd64", tc.previous)
			if (err != nil) != (tc.fail == "yes") || err != nil && !strings.Contains(err.Error(), "forj deploy:unroute --target staging") {
				t.Fatalf("unexpected restore result: %v", err)
			}
			calls, err := os.ReadFile("docker.log")
			if err != nil {
				t.Fatal(err)
			}
			log := string(calls)
			if strings.Contains(log, "ingress drain") != tc.drain || tc.drain && !strings.Contains(log, "ingress drain --domain "+tc.previous+"\n") {
				t.Fatalf("wrong domain drained: %s", log)
			}
			if strings.Contains(log, "ingress check") != (tc.fail == "no") || stack.Domain != "shop.example.com" {
				t.Fatalf("route prepared before draining or destination changed: %s", log)
			}
		})
	}
}

// TestDeploymentHostRoute exercises a fresh runner and two Projects that share one proxy.
func TestDeploymentHostRoute(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	const docker = `#!/bin/sh
test "$1 $2" = "--host ssh://ops@host" || exit 7
shift 2
case "$1 $2" in
"ps -a") test "$MODE" != offline || exit 8; echo "$PROXY";;
"network ls") test "$MODE" != broken || exit 4; echo "$NETWORK";;
"exec forj-ingress") case "$4" in
  list) test "$MODE" != broken || exit 2; echo "$ROUTES";;
  health) ;;
  *) exit 5;;
esac;;
"exec forj-proxy") test "$MODE" != broken || exit 3; echo "$ROUTES";;
*) exit 6;;
esac`
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(docker), 0700); err != nil {
		t.Fatal(err)
	}
	const live = `[{"project":"other","domain":"other.example.com","upstream":"other-web:80"},{"project":"shop","listen":"tcp:9000"},{"project":"shop","domain":"shop.example.com","upstream":"shop-web:3000"}]`
	const proxy = "running forj-ingress go-v1"
	args := []string{"--host", "ssh://ops@host"}
	for _, tc := range []struct{ name, proxy, routes, mode, network, want string }{
		{"fresh daemon", "", "", "", "", ""},
		{"offline", "", "", "offline", "", "proxy ps"},
		{"no routes", proxy, "null", "", "", ""},
		{"raw only", proxy, `[{"project":"shop","listen":"udp:9000"}]`, "", "", ""},
		{"other Project", proxy, `[{"project":"other","domain":"shop.example.com"}]`, "", "", ""},
		{"missing domain", proxy, live, "", "", "FORJ_DOMAIN=shop.example.com"},
		{"nginx", "running forj-ingress nginx-v1", live, "", "", "deploy:unroute"},
		{"pooled", proxy + " pooled", live, "", "", "deploy --domain shop.example.com"},
		{"unknown owner", "running forj-ingress other", live, "", "", "expected one"},
		{"damaged registry", proxy, "bad", "", "", "read ingress routes"},
		{"missing upstream", proxy, `[{"project":"shop","domain":"shop.test"}]`, "", "", "cannot identify"},
		{"duplicate", proxy, `[{"project":"shop","domain":"one.test","upstream":"x"},{"project":"shop","domain":"two.test","upstream":"x"}]`, "", "", "cannot identify"},
		{"unavailable registry", proxy, live, "broken", "", "check existing HTTPS"},
		{"stopped", "forj-ingress go-v1", "", "", "owned", "stopped"},
		{"unrelated stopped", "forj-ingress nginx-v1", "", "", "", ""},
		{"network failed", "forj-ingress go-v1", "", "broken", "", "proxy network"},
		{"legacy match", "running forj-proxy v1", "shop.example.com {", "", "", "managed Caddy"},
		{"legacy none", "running forj-proxy v1", "", "", "", ""},
		{"legacy read failed", "running forj-proxy v1", "", "broken", "", "proxy exec"},
		{"legacy malformed", "running forj-proxy v1", "broken", "", "", "cannot read"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("MODE", tc.mode)
			t.Setenv("PROXY", tc.proxy)
			t.Setenv("ROUTES", tc.routes)
			t.Setenv("NETWORK", tc.network)
			stack := newDeploymentStack("shop")
			if err := stack.prepareProxy(t.Context(), args, "arm64", ""); (err == nil) != (tc.want == "") || err != nil && !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("wanted %q, got %v", tc.want, err)
			}
		})
	}
	t.Setenv("PROXY", proxy)
	t.Setenv("ROUTES", live)
	for _, mode := range []string{"offline", "broken", "ready"} {
		t.Setenv("MODE", mode)
		status := deploymentStatus{Project: "shop", LiveState: "different"}
		err := status.inspectUnboundRoute(t.Context(), args, deploymentRelease{})
		if (err == nil) != (mode == "ready") || err == nil && status.Domain != "shop.example.com" || status.routeHint != "" {
			t.Fatalf("%s: expected the other checkout's route or a lookup error, got %+v, %v", mode, status, err)
		}
	}
	stack := handoffStack()
	stack.Domain = "different.example.com"
	if err := stack.prepareProxy(t.Context(), args, "arm64", ""); err == nil || !strings.Contains(err.Error(), "shop.example.com") {
		t.Fatalf("unexpected domain replacement: %v", err)
	}
	stack.Domain = "shop.example.com"
	if err := stack.checkProjectRoute(t.Context(), args, "staging", stack.Domain); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ROUTES", "shop.example.com {")
	stack.legacyProxy = true
	if err := stack.checkProjectRoute(t.Context(), args, "staging", stack.Domain); err != nil {
		t.Fatal(err)
	}
}

// TestLegacyRouteRecovery exercises the first deployment after a lost history
// write. A live container and an unrelated or stale Caddy route are insufficient.
func TestLegacyRouteRecovery(t *testing.T) {
	const proxy = "running forj-proxy v1"
	const route = "shop.test {\n\treverse_proxy shop-production-web:4000 {"
	for _, tc := range []struct {
		name, owner, route, want string
	}{
		{"active", proxy, route, "recovered"},
		{"older syntax", proxy, "shop.test {\n reverse_proxy shop-production-web:4000", "recovered"},
		{"wrong port", proxy, "shop.test {\n reverse_proxy shop-production-web:3000 {", ""},
		{"wrong upstream", proxy, "shop.test {\n reverse_proxy other-web:4000 {", ""},
		{"wrong domain", proxy, "other.test {\n reverse_proxy shop-production-web:4000 {", ""},
		{"no upstream", proxy, "shop.test {", ""},
		{"no route", proxy, "", ""},
		{"bad route", proxy, "invalid", "cannot read"},
		{"stopped proxy", "forj-proxy v1", route, "proxy exec"},
		{"other engine", "running forj-ingress go-v1", route, "proxy exec"},
		{"ambiguous", proxy + "\nrunning forj-ingress go-v1", route, "proxy exec"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := fakeHost(t, `"ps -a")
 case "$*" in
 *'name=^/forj-(ingress|proxy)$'*) printf '%s\n' "$PROXY";;
 *) echo '{"project":"shop-production","id":"BBBB","service":"app","state":"running","status":"Up (healthy)","build":"AAAA"}';;
 esac;;
"exec forj-ingress") exit 1;;
"exec forj-proxy") test "$7" = shop-production; printf '%s\n' "$ROUTE";;`)
			t.Setenv("PROXY", tc.owner)
			t.Setenv("ROUTE", tc.route)
			r := h.record.History.Active
			r.Domain = "shop.test"
			r.Manifest += "    environment: {API_HTTP_PORT: '4000'}\n"
			h.record.Pending = &pendingRelease{Release: r, Environment: h.record.Environment}
			h.record.History = deploymentHistory{}
			if err := os.WriteFile("owner", []byte("test"), 0600); err != nil {
				t.Fatal(err)
			}
			err := h.recoverPending(t.Context())
			if (tc.want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
			recovered := tc.want == "recovered"
			if (h.record.Pending == nil) != recovered || (h.record.History.Active.ID == r.ID) != recovered {
				t.Fatalf("wrong release promotion, expected recovered=%t", recovered)
			}
			if tc.owner == proxy && tc.route != "" && tc.want != "cannot read" {
				_, err := r.verifyRollbackRoute(t.Context(), nil, r.ID)
				if (err == nil) != recovered {
					t.Fatalf("rollback disagrees with recovery: %v", err)
				}
			}
		})
	}
}

// TestDeploymentChangingHost makes public exposure a deliberate choice at the new destination.
func TestDeploymentChangingHost(t *testing.T) {
	target := deploymentTarget{Host: "old", Domain: "shop.example.com", Ingress: "loopback"}
	for _, tc := range []struct {
		host, domain, ingress, wantDomain, wantMode string
		refuse                                      bool
	}{
		{"new", "", "", "", "", true},
		{"new", "", "loopback", "", "loopback", false},
		{"new", "", "external", "", "external", false},
		{"new", "new.example.org", "", "new.example.org", "", false},
		{"old", "", "", "shop.example.com", "loopback", false},
		{"", "", "", "shop.example.com", "loopback", false},
	} {
		cmd := Cmd{Host: tc.host, Domain: tc.domain, Ingress: tc.ingress}
		err := cmd.resolveTarget(target)
		if tc.refuse {
			if err == nil || !strings.Contains(err.Error(), "different host") {
				t.Fatalf("unexpected route reuse: %v", err)
			}
		} else if err != nil || cmd.Domain != tc.wantDomain || cmd.Ingress != tc.wantMode {
			t.Errorf("got %+v, %v for %+v", cmd, err, tc)
		}
	}
}
