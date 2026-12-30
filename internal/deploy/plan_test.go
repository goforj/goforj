package deploy

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"goforj.dev/console"
	"goforj.dev/internal/commandtest"
	"goforj.dev/internal/compose"
	"goforj.dev/internal/testkit"
)

// writePreviewFixture gives offline tests a checkout without any host tools, generated state or secrets.
func writePreviewFixture(t *testing.T, components string) {
	t.Helper()
	t.Chdir(t.TempDir())
	t.Setenv("PATH", t.TempDir())
	config := "project_name: 24 Hours\nmodule_name: example.com/shop\nrender:\n  components: [" + components + "]\napps:\n  invoices:\n    components: [cli, jobs, scheduler]\n"
	if err := os.WriteFile(".goforj.yml", []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
}

// deploymentPreviewOutput exercises both the command-line flags and the machine-readable stdout contract.
func deploymentPreviewOutput(t *testing.T, args ...string) string {
	t.Helper()
	cmd := Cmd{}
	if _, err := commandtest.Parse(t.Context(), append([]string{"deploy", "--dry-run"}, args...), &cmd); err != nil {
		t.Fatal(err)
	}
	return testkit.CaptureStdout(t, func() {
		if err := cmd.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
	})
}

// TestDeploymentPreview guards the no-contact promise even with explicit installation permission.
func TestDeploymentPreview(t *testing.T) {
	writePreviewFixture(t, "cli, web_api, database_sqlite")
	flags := []string{"--domain", "Shop.EXAMPLE.com.", "--host", "ops@host:2222", "--provision", "--grant-docker-access"}
	human := deploymentPreviewOutput(t, flags...)
	for _, hint := range []string{"app-24-hours-production", "https://shop.example.com", "ports 80 and 443", "app (http)", "invoices (worker, scheduler)", "migrate_app", "Automatic rollback is disabled", "forj host:provision ops@host:2222 --dry-run", "root-equivalent", "Offline preview"} {
		if !strings.Contains(human, hint) {
			t.Errorf("missing %q in %s", hint, human)
		}
	}
	raw := deploymentPreviewOutput(t, append(flags, "--json")...)
	var report deploymentPreview
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		t.Fatalf("invalid JSON %s: %v", raw, err)
	}
	app := report.Apps["app"]
	if !report.DryRun || report.SchemaVersion != 1 || !report.Provision || !report.GrantDockerAccess ||
		report.Environment != "production" || report.Host != "ops@host:2222" || report.Domain != "shop.example.com" ||
		report.Override || len(report.Apps) != 2 || app.HTTP != "https" || app.Database != "sqlite" || app.DatabaseOwner != "volume" ||
		app.InternalPort != "3000" || report.Apps["invoices"].HTTP != "" || strings.Join(report.Migrations, ",") != "migrate_app" {
		t.Fatal(raw)
	}
	files, err := os.ReadDir(".")
	if err != nil || len(files) != 1 || files[0].Name() != ".goforj.yml" {
		t.Fatalf("preview wrote files: %v %v", files, err)
	}
}

// TestDeploymentPreviewCommand keeps the suggested command copyable without making saved settings explicit.
func TestDeploymentPreviewCommand(t *testing.T) {
	writePreviewFixture(t, "cli, web_api")
	check := func(chooseHost bool, want string, flags ...string) {
		t.Helper()
		got := deploymentPreviewOutput(t, flags...)
		if !strings.HasSuffix(got, "\n  "+want+"\n") || strings.Contains(got, "choose an SSH host") != chooseHost {
			t.Errorf("expected %q as the last line:\n%s", want, got)
		}
	}
	check(true, "forj deploy")
	check(false, "forj deploy --no-interaction", "--no-interaction")
	check(false, "forj deploy --host ops@shop:2222 --domain shop.example.com --ingress loopback --publish 9000:7000/tcp,9000:7000/udp --provision --grant-docker-access",
		"--host", "ops@shop:2222", "--provision", "--grant-docker-access", "--domain", "shop.example.com", "--ingress", "loopback",
		"--publish", "9000:7000/tcp", "--publish", "9000:7000/udp")
	check(false, "forj deploy --publish none --no-interaction --verbose", "--no-interaction", "--verbose", "--publish", "none")
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	saved := newDeploymentStack("shop-production")
	saved.Domain = "shop.example.com"
	if err := saved.bindSource("ops@host"); err != nil {
		t.Fatal(err)
	}
	check(false, "forj deploy")
	check(false, "forj deploy --publish 8000:3000", "--publish", "8000:3000")
	revision := strings.Repeat("b", 40)
	if got := (Cmd{Revision: revision, DryRun: true}).deployCommand(); got != "forj deploy --revision "+revision {
		t.Fatal(got)
	}
}

// TestDeploymentExposure distinguishes a loopback binding from a second path to the same HTTP port.
func TestDeploymentExposure(t *testing.T) {
	writePreviewFixture(t, "cli, web_api")
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	plan, err := planDeployment()
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.route("shop.example.com"); err != nil {
		t.Fatal(err)
	}
	if err := plan.publishPorts([]string{"9001:3000", "9000:3000", "9002:3000/udp", "9003:invoices:3000"}); err != nil {
		t.Fatal(err)
	}
	if err := plan.bindSource("ops@host"); err != nil {
		t.Fatal(err)
	}
	const saved = "--ingress loopback keeps https://shop.example.com public"
	const plain = "Public HTTP on TCP 9000, 9001 reaches app:3000 without TLS"
	preview := deploymentPreviewOutput(t, "--ingress", "loopback")
	if !strings.Contains(preview, saved) || !strings.Contains(preview, "forj deploy:unroute") || !strings.Contains(preview, plain) {
		t.Fatal(preview)
	}
	original := deploymentProgress
	t.Cleanup(func() { deploymentProgress = original })
	var out strings.Builder
	deploymentProgress = console.New(console.Config{Stdout: &out, Stderr: &out})
	plan.keepHTTPS = true
	plan.reportChanges()
	if !strings.Contains(out.String(), saved) || !strings.Contains(out.String(), plain) {
		t.Fatal(out.String())
	}
	if err := forgetDomain(); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"loopback", "external"} {
		preview = deploymentPreviewOutput(t, "--ingress", mode)
		if strings.Contains(preview, "Private port") || strings.Contains(preview, saved) || !strings.Contains(preview, plain) {
			t.Fatal(preview)
		}
	}
	preview = deploymentPreviewOutput(t, "--publish", "9001:3000/udp", "--publish", "9002:3001")
	if strings.Contains(preview, "without TLS") || !strings.Contains(preview, "Private port") {
		t.Fatal(preview)
	}
}

// TestDeploymentAboutGuidance keeps examples usable when an App name is also a command.
func TestDeploymentAboutGuidance(t *testing.T) {
	for _, tc := range []struct {
		apps []string
		want string
	}{
		{[]string{"app", "admin"}, "forj use production about"},
		{[]string{"app", "about"}, "forj use production app about"},
		{[]string{"logs", "worker"}, "forj use production -- logs about"},
		{[]string{"about"}, "forj use production about about"},
		{[]string{"help"}, "forj use production -- help about"},
	} {
		apps := make(map[string]struct{})
		for _, name := range tc.apps {
			apps[name] = struct{}{}
		}
		if got := deploymentAbout("forj use production", apps); got != tc.want {
			t.Errorf("%v: got %q, want %q", tc.apps, got, tc.want)
		}
	}
}

// TestDeploymentManagedPreview keeps a managed preview offline and reusable from the next checkout command.
func TestDeploymentManagedPreview(t *testing.T) {
	t.Setenv("FORJ_INGRESS_IMAGE", "")
	for _, mode := range []string{"native", "pooled"} {
		t.Run(mode, func(t *testing.T) {
			writePreviewFixture(t, "cli, web_api")
			output := deploymentPreviewOutput(t, "--domain", "shop.example.com")
			if !strings.Contains(output, "https://shop.example.com (ports 80 and 443)") || strings.Count(output, "GoForj Ingress") != 1 {
				t.Fatal(output)
			}
			if strings.Contains(output, "HTTP/1.1") || strings.Contains(output, "pooled") || strings.Contains(output, "--ingress native") {
				t.Fatal(output)
			}
			if err := os.MkdirAll(deploymentDir, 0700); err != nil {
				t.Fatal(err)
			}
			saved := newDeploymentStack("shop-production")
			saved.Ingress, saved.Domain = mode, "shop.example.com"
			if err := saved.bindSource("deploy@host"); err != nil {
				t.Fatal(err)
			}
			raw := deploymentPreviewOutput(t, "--json")
			var report deploymentPreview
			if err := json.Unmarshal([]byte(raw), &report); err != nil || report.Ingress != "loopback" || report.Domain != saved.Domain || report.Host != "deploy@host" {
				t.Fatal(raw, err)
			}
		})
	}
}

// TestDeploymentPreviewDestination verifies Docker's selection order without reading a Docker configuration.
func TestDeploymentPreviewDestination(t *testing.T) {
	writePreviewFixture(t, "cli, web_api")
	const socket = "unix:///private/fixture.sock"
	for _, tc := range []struct{ name, endpoint, host, want string }{
		{"", socket, "", "the host selected by DOCKER_HOST"},
		{"lab-2", "", "", `Docker context "lab-2"`},
		{"ssh://private.invalid", "", "", "the context selected by DOCKER_CONTEXT"},
		{"lab-2", socket, "", "the Docker environment (both DOCKER_HOST and DOCKER_CONTEXT are set)"},
		{"lab-2", socket, "ops@server", "ops@server"},
	} {
		t.Setenv("DOCKER_CONTEXT", tc.name)
		t.Setenv("DOCKER_HOST", tc.endpoint)
		var args []string
		if tc.host != "" {
			args = []string{"--host", tc.host}
		}
		output := deploymentPreviewOutput(t, args...)
		if !strings.Contains(output, "Target     "+tc.want+"\n") || strings.Contains(output, "private.invalid") || strings.Contains(output, "fixture.sock") {
			t.Errorf("expected target %q without endpoint URLs", tc.want)
		}
	}
}

// TestDeploymentPreviewInputs prevents previews from exposing operator credentials or guessing public endpoints.
func TestDeploymentPreviewInputs(t *testing.T) {
	writePreviewFixture(t, "cli, web_api, database_postgres, docker")
	t.Setenv("DOCKER_CONTEXT", "")
	t.Setenv("DOCKER_HOST", "")
	if output := deploymentPreviewOutput(t); !strings.Contains(output, "Private port") || !strings.Contains(output, "postgres (compose)") || !strings.Contains(output, "active Docker context") {
		t.Fatal(output)
	}
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	saved := newDeploymentStack("app-24-hours-production")
	saved.Ingress = "external"
	if err := saved.bindSource("saved@host"); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{
		".env":                  "DB_HOST=db.private\nDB_PORT=5432\nDB_DATABASE=private\nDB_USERNAME=secret-test-owner\nDB_PASSWORD=synthetic-secret\n",
		"compose.override.yaml": "services: {app: {environment: {ACCESS_TOKEN: private-example}}}\n",
	} {
		if err := os.WriteFile(filepath.Join(deploymentDir, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	human, machine := deploymentPreviewOutput(t), deploymentPreviewOutput(t, "--json")
	for _, secret := range []string{"private", "synthetic-secret", "secret-test-owner", "DB_PASSWORD", "ACCESS_TOKEN"} {
		if strings.Contains(human+machine, secret) {
			t.Errorf("preview disclosed %q", secret)
		}
	}
	for _, hint := range []string{"saved@host", "Internal port 3000", "postgres (external)", "compose.override.yaml"} {
		if !strings.Contains(human, hint) {
			t.Errorf("missing %q in %s", hint, human)
		}
	}
	if !strings.Contains(machine, `"compose_override":true`) || !strings.Contains(machine, `"database_owner":"external"`) {
		t.Fatal(machine)
	}
}

// TestDeploymentAuxiliaryCommands keeps CLI utilities in the Project without creating idle services.
func TestDeploymentAuxiliaryCommands(t *testing.T) {
	writePreviewFixture(t, "cli, web_api, jobs, events, cache, storage")
	write := func(root, extra string) {
		t.Helper()
		cfg := "project_name: shop\nmodule_name: example.com/shop\nrender:\n  components: [" + root + "]\napps:\n  importer:\n    components: [" + extra + "]\n"
		if err := os.WriteFile(".goforj.yml", []byte(cfg), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("cli, web_api, jobs, events, cache, storage", "cli")
	var report deploymentPreview
	if err := json.Unmarshal([]byte(deploymentPreviewOutput(t, "--json")), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Apps) != 1 || len(report.Apps["app"].Defaults) != 4 || strings.Join(report.Excluded, ",") != "importer" {
		t.Fatalf("missing resource defaults or skipped Apps: %+v", report)
	}
	output := deploymentPreviewOutput(t, "--domain", "demo.test")
	for _, want := range []string{"importer (CLI only)", "in-memory cache", "in-process queue", "in-process events", "local storage", "forj use production about", "https://demo.test (ports 80 and 443)\n  Proxy      Reuse the host proxy or start GoForj Ingress"} {
		if !strings.Contains(output, want) {
			t.Fatalf("missing %q in %s", want, output)
		}
	}
	write("cli", "cli, jobs")
	p, err := planDeployment()
	if err != nil || deploymentAbout("forj use production", p.Apps) != "forj use production importer about" || strings.Join(p.excluded, ",") != "app" {
		t.Fatalf("named runtime: %+v, %v", p, err)
	}
	write("cli", "cli")
	if err := (&Cmd{Host: "ops@host", Provision: true}).Run(t.Context()); err == nil || !strings.Contains(err.Error(), "no HTTP, worker or scheduler") {
		t.Fatalf("expected an early error: %v", err)
	}
}

// TestDeploymentPreflight ensures invalid local inputs fail before a host can be provisioned.
func TestDeploymentPreflight(t *testing.T) {
	for _, tc := range []struct{ components, file, domain, want string }{
		{"cli, jobs", "", "shop.example.com", "requires a default HTTP App"},
		{"cli, web_api", "compose.yaml", "", "refusing to replace"},
		{"cli, web_api", "compose.override.yaml", "", "expected a file"},
		{"cli, web_api, database_postgres", ".env", "", "DB_PORT"},
	} {
		t.Run(tc.components+tc.file, func(t *testing.T) {
			writePreviewFixture(t, tc.components)
			if tc.file != "" {
				if err := os.MkdirAll(deploymentDir, 0700); err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(deploymentDir, tc.file)
				if tc.file == "compose.override.yaml" {
					if err := os.Mkdir(path, 0700); err != nil {
						t.Fatal(err)
					}
				} else if err := os.WriteFile(path, []byte("DB_HOST=db.private\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			for _, dry := range []bool{true, false} {
				c := Cmd{DryRun: dry, Host: "ops@host", Provision: true, Domain: tc.domain}
				if err := c.Run(t.Context()); err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("dry=%v expected %q, got %v", dry, tc.want, err)
				}
			}
		})
	}
}

// TestDeploymentMissingPassword protects a partially restored file before a render can rewrite it.
func TestDeploymentMissingPassword(t *testing.T) {
	const key = "FORJ_APP_APP_DB_PASSWORD"
	for _, source := range []string{"bundle", "history", "invalid history", "new", "restored"} {
		t.Run(source, func(t *testing.T) {
			writePreviewFixture(t, "cli, web_api, database_postgres, docker")
			if err := os.MkdirAll(deploymentDir, 0700); err != nil {
				t.Fatal(err)
			}
			manifest := deploymentHeader + "password: " + compose.FileValue(key) + "\n"
			env := "APP_NAME=shop\n"
			switch source {
			case "history", "invalid history":
				if err := os.MkdirAll(filepath.Dir(releaseHistoryPath), 0700); err != nil {
					t.Fatal(err)
				}
				env += key + "=\n"
				if source == "invalid history" {
					if err := os.WriteFile(releaseHistoryPath, []byte("{"), 0600); err != nil {
						t.Fatal(err)
					}
				} else if err := (deploymentHistory{}).record(deploymentRelease{Project: "app-24-hours-production", Manifest: manifest}); err != nil {
					t.Fatal(err)
				}
			case "restored", "bundle":
				if source == "restored" {
					env += key + "=restored\n"
				}
				if err := os.WriteFile(deploymentDir+"/compose.yaml", []byte(manifest), 0600); err != nil {
					t.Fatal(err)
				}
			}
			path := deploymentDir + "/.env"
			if err := os.WriteFile(path, []byte(env), 0600); err != nil {
				t.Fatal(err)
			}
			plan, err := planDeployment()
			switch source {
			case "new":
				if err != nil || plan.newPasswordKeys["database_app"] != key {
					t.Fatalf("expected a check for the new database: %v", err)
				}
			case "restored":
				if err != nil || len(plan.newPasswordKeys) != 0 {
					t.Fatalf("unexpected password generation: %v", err)
				}
			case "invalid history":
				if err == nil || !strings.Contains(err.Error(), releaseHistoryPath) {
					t.Fatalf("ignored invalid history: %v", err)
				}
			default:
				if err == nil || !strings.Contains(err.Error(), "Restore "+key+" in "+path) {
					t.Fatalf("expected password recovery advice: %v", err)
				}
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != env {
				t.Fatalf("planning changed the environment: %v", err)
			}
		})
	}
}

// TestDeploymentPasswordChange keeps a mid-build edit from bypassing the planned volume check.
func TestDeploymentPasswordChange(t *testing.T) {
	writePreviewFixture(t, "cli, web_api, database_postgres, docker")
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	const path = deploymentDir + "/.env"
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("APP_NAME=shop\n")
	if output := deploymentPreviewOutput(t); !strings.Contains(output, "Add passwords for new databases") {
		t.Fatal(output)
	}
	write("FORJ_APP_APP_DB_PASSWORD=fixture\n")
	plan, err := planDeployment()
	if err != nil {
		t.Fatal(err)
	}
	write("APP_NAME=shop\n")
	if err := plan.render(); err == nil || !strings.Contains(err.Error(), "changed during the build") {
		t.Fatalf("expected a changed credential warning: %v", err)
	}
	if _, err := os.Stat(deploymentDir + "/compose.yaml"); !os.IsNotExist(err) {
		t.Fatalf("published after an unexpected change: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := plan.checkDatabasePasswords(""); !os.IsNotExist(err) {
		t.Fatalf("ignored missing production file: %v", err)
	}
	if err := plan.ensureCredentials(deploymentDir); !os.IsNotExist(err) {
		t.Fatalf("generated a password for a missing file: %v", err)
	}
}

// TestDeploymentMissingEnvironment requires recovery before a build or connection to a host.
func TestDeploymentMissingEnvironment(t *testing.T) {
	for _, marker := range []string{releaseHistoryPath, deploymentDir + "/forj.deploy.yml"} {
		t.Run(marker, func(t *testing.T) {
			writePreviewFixture(t, "cli, web_api")
			if err := os.MkdirAll(filepath.Dir(marker), 0700); err != nil {
				t.Fatal(err)
			}
			data := deploymentHeader
			if marker == releaseHistoryPath {
				data = `{"Active":{"Project":"app-24-hours-production"}}`
			}
			if err := os.WriteFile(marker, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			for _, run := range []func(context.Context) error{
				(&Cmd{DryRun: true}).Run, (&Cmd{Host: "ops@host", Provision: true}).Run, (&RenderCmd{}).Run,
			} {
				if err := run(t.Context()); err == nil || !strings.Contains(err.Error(), "Restore "+filepath.Join(deploymentDir, ".env")) {
					t.Fatalf("missing recovery hint: %v", err)
				}
				if _, err := os.Stat(deploymentDir + "/.env"); !os.IsNotExist(err) {
					t.Fatalf("credentials were regenerated: %v", err)
				}
			}
		})
	}
}

// TestDeploymentUnreadableEnvironment prevents filesystem errors from looking like a new deployment.
func TestDeploymentUnreadableEnvironment(t *testing.T) {
	for _, path := range []string{"deploy", "_data"} {
		t.Run(path, func(t *testing.T) {
			t.Chdir(t.TempDir())
			if err := os.Symlink(path, path); err != nil {
				t.Skipf("symlink unavailable: %v", err)
			}
			if create, err := needsDeploymentEnvironment(); err == nil || create {
				t.Fatalf("allowed initialization through an unreadable %s: %v", path, err)
			}
		})
	}
}

// TestDeploymentEnvironmentChanges catches a file appearing or disappearing during a build.
func TestDeploymentEnvironmentChanges(t *testing.T) {
	writePreviewFixture(t, "cli, web_api")
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	if output := deploymentPreviewOutput(t); !strings.Contains(output, "GoForj creates deploy/production/.env") {
		t.Fatal(output)
	}
	first, err := planDeployment()
	if err != nil {
		t.Fatal(err)
	}
	const path = deploymentDir + "/.env"
	if err := os.WriteFile(path, []byte("APP_KEY=fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := first.render(); err == nil || !strings.Contains(err.Error(), "changed during the build") {
		t.Fatal(err)
	}
	repeat, err := planDeployment()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := repeat.render(); err == nil || !strings.Contains(err.Error(), "changed during the build") {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := repeat.render(); err == nil || !strings.Contains(err.Error(), "regular file") {
		t.Fatal(err)
	}
}

// TestDeploymentRequiresProject provides the same recovery step with and without a deployment lock.
func TestDeploymentRequiresProject(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, dry := range []bool{true, false} {
		c := Cmd{DryRun: dry}
		if err := c.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "Project root") {
			t.Fatalf("dry=%v got %v", dry, err)
		}
	}
}
