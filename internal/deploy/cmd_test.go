package deploy

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"goforj.dev/internal/compose"
	"goforj.dev/internal/descriptor"
	"goforj.dev/project"
	"gopkg.in/yaml.v3"
)

// TestDeploymentPrivateURL keeps the first link useful for both APIs and browser Apps.
func TestDeploymentPrivateURL(t *testing.T) {
	for _, webUI := range []bool{false, true} {
		stack := newDeploymentStack("shop")
		stack.addApp(descriptor.App{Name: "app", Runtimes: []descriptor.Runtime{{DefaultPort: 3000}}}, project.Components{WebAPI: true, WebUI: webUI})
		app := stack.Roles["app"]
		app.Address = "127.0.0.1:42001"
		want := "http://" + app.Address
		if !webUI {
			want += "/-/ready"
		}
		if got := app.privateURL(); got != want {
			t.Fatalf("Web UI %t: got %s, want %s", webUI, got, want)
		}
		raw, err := json.Marshal(app)
		if err != nil || string(raw) != `{"roles":["http"],"address":"127.0.0.1:42001"}` {
			t.Fatalf("unexpected deployment report: %s, %v", raw, err)
		}
	}
}

// TestDeploymentManagedAppEnvironment keeps dotenv App overlays from changing generated production listeners and data paths.
func TestDeploymentManagedAppEnvironment(t *testing.T) {
	for _, name := range []string{"app", "admin", "customer-portal"} {
		t.Run(name, func(t *testing.T) {
			stack := newDeploymentStack("shop")
			stack.addApp(descriptor.App{Name: name, Runtimes: []descriptor.Runtime{{DefaultPort: 3007}}}, project.Components{WebAPI: true, DatabaseSQLite: true})
			env := stack.Services[name]["environment"].(map[string]string)
			want := map[string]string{
				"FORJ_APP": name, "APP_NAME": name, "APP_ENV": "production", "APP_DEBUG": "0", "LIGHTHOUSE_ENABLED": "false",
				"API_HTTP_HOST": "0.0.0.0", "API_HTTP_PORT": "3007", "PORT": "",
				"DB_DRIVER": "sqlite", "DB_DATABASE": "/data/_data/sqlite/app.db",
			}
			prefix := project.AppEnvironmentPrefix(name)
			for key, value := range want {
				if got, found := env[key]; !found || got != value {
					t.Errorf("%s = %q (present: %t), want %q", key, got, found, value)
				}
				if prefix != "" && key != "FORJ_APP" {
					if got, found := env[prefix+"_"+key]; !found || got != value {
						t.Errorf("App overlay %s_%s = %q (present: %t), want %q", prefix, key, got, found, value)
					}
				}
			}
			expectedFields := len(want)
			if prefix != "" {
				expectedFields += len(want) - 1
			}
			if len(env) != expectedFields {
				t.Fatalf("unexpected managed environment fields: %v", env)
			}
			ports := stack.Services[name]["ports"].([]string)
			probe := stack.Services[name]["healthcheck"].(map[string]any)["test"].([]string)
			if len(ports) != 1 || ports[0] != "127.0.0.1::"+env["API_HTTP_PORT"] || probe[4] != "http://127.0.0.1:"+env["API_HTTP_PORT"] {
				t.Fatalf("listener, host publication and readiness disagree: %v %v", ports, probe)
			}
			migrationEnv := stack.Services["migrate_"+name]["environment"].(map[string]string)
			if migrationEnv["DB_DATABASE"] != want["DB_DATABASE"] || prefix != "" && migrationEnv[prefix+"_DB_DATABASE"] != want["DB_DATABASE"] {
				t.Fatal("migration does not use the managed App data path")
			}
		})
	}

	stack := newDeploymentStack("shop")
	stack.addApp(descriptor.App{Name: "worker"}, project.Components{Jobs: true})
	env := stack.Services["worker"]["environment"].(map[string]string)
	if env["FORJ_APP"] != "worker" || env["WORKER_APP_ENV"] != "production" || env["WORKER_APP_DEBUG"] != "0" {
		t.Fatal("worker App overlays can change the generated production policy")
	}
	for _, key := range []string{"API_HTTP_HOST", "API_HTTP_PORT", "PORT", "DB_DRIVER", "DB_DATABASE"} {
		if _, found := env[key]; found {
			t.Errorf("worker unexpectedly manages %s", key)
		}
		if _, found := env["WORKER_"+key]; found {
			t.Errorf("worker unexpectedly manages WORKER_%s", key)
		}
	}
}

// TestDeploymentBundle checks private state and repeat rendering across Apps.
func TestDeploymentBundle(t *testing.T) {
	t.Chdir(t.TempDir())
	dir := deploymentDir
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	read := func(name string) []byte {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	stack := newDeploymentStack("test-production")
	cfg := &project.Config{Render: project.RenderConfig{Components: project.Components{WebAPI: true, DatabaseSQLite: true}}, Apps: map[string]project.AppConfig{"worker": {Components: project.Components{Jobs: true}}}}
	apps := descriptor.Apps(cfg, []project.App{project.DefaultApp(), project.AppForName("worker")})
	for _, app := range apps {
		stack.addApp(app, descriptor.AppComponents(cfg, app.Name))
		stack.setImage(app.Name, "./build", "arm64")
	}
	if strings.Join(stack.Roles["worker"].Roles, ",") != "worker" || strings.Join(stack.Roles["app"].Roles, ",") != "http" {
		t.Fatal("unexpected deployment roles")
	}
	if stack.Services["worker"]["stop_grace_period"] != "35s" {
		t.Fatal("worker grace is shorter than the default App shutdown budget")
	}
	if stack.Services["app"]["healthcheck"] == nil || stack.Services["migrate_app"] == nil || stack.Services["worker"]["healthcheck"] != nil || stack.Services["worker"]["ports"] != nil {
		t.Fatal("unexpected HTTP or migration ownership")
	}
	if err := os.WriteFile(filepath.Join(dir, "compose.override.yaml"), []byte("services: {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := stack.publish(dir); err != nil {
		t.Fatal(err)
	}
	before := read("compose.yaml")
	private := read(".env")
	if bytes.Equal(private, read(".env.example")) {
		t.Fatal("missing production secrets")
	}
	if err := stack.publish(dir); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, read("compose.yaml")) || !bytes.Equal(private, read(".env")) {
		t.Fatal("repeat render changed the release or private state")
	}
	if !strings.Contains(string(read("forj.deploy.yml")), "compose.override.yaml") {
		t.Fatal("missing owner override")
	}
	if err := stack.bindSource("user@host"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{deploymentDir + ".yml", filepath.Join(dir, "forj.deploy.yml")} {
		data, err := os.ReadFile(name)
		var binding struct{ Migrations []string }
		if err != nil || yaml.Unmarshal(data, &binding) != nil || strings.Join(binding.Migrations, ",") != "migrate_app" {
			t.Fatalf("incorrect migration ownership in %s", name)
		}
	}
	if host, err := deploymentDestination(); err != nil || host.Host != "user@host" {
		t.Fatalf("destination %q: %v", host.Host, err)
	}
	if err := os.WriteFile(deploymentDir+".yml", []byte("host: owner"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := deploymentDestination(); err == nil {
		t.Fatal("accepted an owner-managed binding")
	}
}

// TestDeploymentDatabase verifies that credentials, internal endpoints and volumes agree.
func TestDeploymentDatabase(t *testing.T) {
	for _, driver := range []string{"postgres", "mysql"} {
		t.Run(driver, func(t *testing.T) {
			dir := t.TempDir()
			stack := newDeploymentStack("test-production")
			c := project.Components{WebAPI: true, DatabasePostgres: driver == "postgres", DatabaseMySQL: driver == "mysql"}
			stack.addApp(descriptor.App{Name: "app"}, c)
			stack.setImage("app", "./image", "amd64")
			port := 5432
			if driver == "mysql" {
				port = 3306
			}
			requirement := descriptor.ServiceRequirement{Kind: "database", Owner: "compose", Driver: driver, Consumers: []string{"app"}, Endpoints: []descriptor.ServiceEndpoint{{NativePort: port}}}
			if err := stack.database("app", c, []descriptor.ServiceRequirement{requirement}); err != nil {
				t.Fatal(err)
			}
			env := stack.Services["app"]["environment"].(map[string]string)
			db := stack.Services[env["DB_HOST"]]
			if env["DB_PORT"] == "" || db["ports"] != nil || db["profiles"] != nil || db["healthcheck"] == nil || db["image"] == nil {
				t.Fatal("incomplete or publicly exposed database")
			}
			if driver == "postgres" {
				test := db["healthcheck"].(map[string]any)["test"].([]string)
				if !strings.Contains(strings.Join(test, " "), "pg_isready -h 127.0.0.1") {
					t.Fatal("the socket-only initialization server cannot accept App connections")
				}
			}
			if err := stack.publish(dir); err != nil {
				t.Fatal(err)
			}
			saved, err := os.ReadFile(filepath.Join(dir, ".env"))
			if err != nil {
				t.Fatal(err)
			}
			if err := stack.publish(dir); err != nil {
				t.Fatal(err)
			}
			again, err := os.ReadFile(filepath.Join(dir, ".env"))
			if err != nil || !bytes.Equal(saved, again) {
				t.Fatal("database password changed")
			}
			manifest, err := yaml.Marshal(stack)
			if err != nil || !bytes.Contains(manifest, []byte("FORJ_APP_APP_DB_PASSWORD")) {
				t.Fatal("missing password reference")
			}
			requirement.Owner = "external"
			if err := stack.database("app", c, []descriptor.ServiceRequirement{requirement}); err == nil {
				t.Fatal("adopted an external database")
			}
			if err := stack.database("app", c, nil); err == nil {
				t.Fatal("ignored an unresolved database")
			}
		})
	}
}

// TestDeploymentDockerUnavailable keeps remediation specific to the selected destination.
func TestDeploymentDockerUnavailable(t *testing.T) {
	t.Chdir(t.TempDir())
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	if err := os.WriteFile(".goforj.yml", []byte("project_name: Shop\nrender:\n  components: [cli, web_api]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := Cmd{Host: "user@host"}
	if err := cmd.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "Docker CLI with Compose on this machine") {
		t.Fatalf("missing Docker CLI: %v", err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\n[ \"$*\" = \"compose version --short\" ] && exit 0\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ host, hint string }{
		{"", "Check docker context show and docker info"},
		{"user@host:2222", "forj host:provision user@host:2222 --dry-run"},
	} {
		cmd := Cmd{Host: tc.host, NoInteraction: true}
		if err := cmd.Run(t.Context()); err == nil || !strings.Contains(err.Error(), tc.hint) {
			t.Fatalf("want %q, got %v", tc.hint, err)
		}
	}
}

// TestDeploymentProvisionRequiresExplicitHost prevents a saved destination from authorizing host changes.
func TestDeploymentProvisionRequiresExplicitHost(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile(".goforj.yml", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := newDeploymentStack("test-production").bindSource("user@saved"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		cmd  Cmd
		want string
	}{
		{Cmd{Provision: true}, "specify --host"},
		{Cmd{GrantDockerAccess: true}, "requires --provision"},
		{Cmd{Provision: true, Host: "-invalid"}, "expected an SSH host"},
	} {
		if err := tc.cmd.Run(t.Context()); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("want %q, got %v", tc.want, err)
		}
	}
}

// TestDeploymentTunnel covers custom SSH ports and ignores untrusted or public port output.
func TestDeploymentTunnel(t *testing.T) {
	endpoints := []string{"127.0.0.1:4001", "127.0.0.1:4002", "0.0.0.0:80", "bad", "127.0.0.1:0", "127.0.0.1:bad"}
	if got := deploymentTunnel("user@host:2222", endpoints); got != "ssh -N -L 127.0.0.1:4001:127.0.0.1:4001 -L 127.0.0.1:4002:127.0.0.1:4002 -p 2222 user@host" {
		t.Fatal(got)
	}
	if deploymentTunnel("", endpoints) != "" || deploymentTunnel("host", nil) != "" {
		t.Fatal("unexpected tunnel for local or private services")
	}
}

// TestDeploymentExternalDatabase ensures migration and runtime share production settings without embedding values.
func TestDeploymentExternalDatabase(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	c := project.Components{DatabasePostgres: true, WebAPI: true}
	for _, name := range []string{"app", "admin"} {
		prefix := ""
		if name == "admin" {
			prefix = "ADMIN_"
		}
		req := descriptor.ServiceRequirement{Owner: "compose", Kind: "database", Driver: "postgres", Consumers: []string{name}}
		run := func(values string) (deploymentStack, error) {
			t.Helper()
			if err := os.WriteFile(deploymentDir+"/.env", []byte(strings.ReplaceAll(values, "DB_", prefix+"DB_")), 0600); err != nil {
				t.Fatal(err)
			}
			stack := newDeploymentStack("fixture")
			stack.addApp(descriptor.App{Name: name}, c)
			stack.setImage(name, "./app", "amd64")
			err := stack.database(name, c, []descriptor.ServiceRequirement{req})
			return stack, err
		}
		values := "DB_HOST=private.test\nDB_PORT=5432\nDB_DATABASE=private_fixture\nDB_USERNAME=example\nDB_PASSWORD=synthetic-secret\n"
		for _, invalid := range []string{"DB_HOST=\n", "DB_HOST=server\n", strings.Replace(values, "5432", "0", 1), strings.Replace(values, "5432", "bad", 1)} {
			if _, err := run(invalid); err == nil {
				t.Fatal("incomplete external settings fell back to local service")
			}
		}
		stack, err := run(values)
		if err != nil {
			t.Fatal(err)
		}
		if len(stack.Services) != 2 || stack.Services["migrate_"+name]["depends_on"] != nil || len(stack.passwordKeys) != 0 {
			t.Fatal("external database created local state")
		}
		data, err := yaml.Marshal(stack)
		if err != nil || bytes.Contains(data, []byte("synthetic-secret")) || bytes.Contains(data, []byte("private.test")) {
			t.Fatal("embedded private settings")
		}
		for _, service := range []string{name, "migrate_" + name} {
			env := stack.Services[service]["environment"].(map[string]string)
			for _, key := range []string{"DB_HOST", "DB_PORT", "DB_DATABASE", "DB_USERNAME", "DB_PASSWORD"} {
				if env[key] != compose.FileValue(prefix+key) || env[prefix+key] != env[key] {
					t.Fatalf("%s lost production reference for %s", service, key)
				}
			}
		}
	}
}
