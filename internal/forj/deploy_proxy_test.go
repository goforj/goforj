package forj

import (
	"os"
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
