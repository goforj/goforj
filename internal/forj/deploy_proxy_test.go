package forj

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"goforj.dev/project"
)

// TestDeploymentDomain excludes Caddyfile syntax and address literals from the routing input.
func TestDeploymentDomain(t *testing.T) {
	for _, value := range []string{"localhost", "foo..example", ".example", "-foo.example", "api.example:443", "https://api.example", "127.0.0.1", "*.example", "example.com\n}", strings.Repeat("a", 64) + ".com", strings.Repeat("abc.", 64) + "com"} {
		if _, err := deploymentDomain(value); err == nil {
			t.Errorf("accepted %q", value)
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
	for _, app := range projectDescribeApps(cfg, []project.App{project.DefaultApp(), project.AppForName("admin")}) {
		stack.addApp(app, cfg.Render.Components, "./image", "amd64")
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
	for _, app := range projectDescribeApps(cfg, []project.App{project.DefaultApp(), project.AppForName("worker")}) {
		stack.addApp(app, projectDescribeAppComponents(cfg, app.Name), "./build", "amd64")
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
