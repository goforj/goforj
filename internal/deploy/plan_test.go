package deploy

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"goforj.dev/console"
	"goforj.dev/internal/commandtest"
	"goforj.dev/internal/compose"
	"goforj.dev/internal/deploy/targets"
	"goforj.dev/internal/testkit"
)

// TestComposeContainerCollision catches foreign and unowned names even when
// another target has stopped its App without removing the container.
func TestComposeContainerCollision(t *testing.T) {
	for _, tc := range []struct{ name, response, want string }{
		{"available", "exit 0", ""},
		{"scaled", "echo 'shop-qa-east-app-3|shop-qa-east'", ""},
		{"neighbour", "echo 'shop-qa-east-app-1|shop-qa'", "shop-qa-east-app-1 already exists outside shop-qa-east"},
		{"standalone", "echo 'shop-qa-east-app-1|'", "container_name"},
		{"malformed", "echo 'unknown'", "verify Docker container ownership"},
		{"unavailable", "exit 1", "check Compose container names"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeHost(t, `"ps -a") `+tc.response+`;;`)
			stack := newDeploymentStack("shop-qa-east")
			stack.Services["app"] = map[string]any{}
			stack.Services["jobs.v2"] = map[string]any{}
			err := stack.checkContainerNames(t.Context(), []string{"--context", "fixture"})
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("container preflight returned %v, want %q", err, tc.want)
			}
			calls, err := os.ReadFile("docker.log")
			if err != nil || !strings.Contains(string(calls), `--context fixture ps -a --filter name=^/shop-qa-east-(app|jobs\.v2)-[0-9]+$`) {
				t.Fatalf("wrong host or name filter: %s, %v", calls, err)
			}
		})
	}
}

// writePreviewFixture gives offline tests a checkout without any host tools, generated state or secrets.
func writePreviewFixture(t *testing.T, components string) {
	t.Helper()
	t.Chdir(t.TempDir())
	t.Setenv("FORJ_CONFIG_DIR", t.TempDir())
	t.Setenv("CI", "")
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
	for _, hint := range []string{"app-24-hours-production", "https://shop.example.com", "ports 80 and 443", "app (http)", "invoices (worker, scheduler)", "migrate_app", "automatic rollback and forj deploy:rollback, even for code-only updates", "forj host:provision ops@host:2222 --dry-run", "root-equivalent", "Offline preview"} {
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
		report.Environment != "production" || report.Context != "" || report.Host != "ops@host:2222" || report.Domain != "shop.example.com" || report.RollbackReason != migrationRollbackReason ||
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
		expectHost := strings.Contains(want, "USER@HOST")
		if strings.Contains(got, "SSH host required") != expectHost || expectHost && strings.Contains(got, "active Docker context") {
			t.Errorf("destination contradicts %q:\n%s", want, got)
		}
		if !strings.HasSuffix(got, "\n  "+want+"\n") || strings.Contains(got, "choose an SSH host") != chooseHost {
			t.Errorf("expected %q as the last line:\n%s", want, got)
		}
	}
	check(true, "forj deploy")
	check(false, "forj deploy --no-interaction --host USER@HOST", "--no-interaction")
	check(false, "forj deploy --host ops@shop:2222 --domain shop.example.com --ingress loopback --publish 9000:7000/tcp,9000:7000/udp --provision --grant-docker-access",
		"--host", "ops@shop:2222", "--provision", "--grant-docker-access", "--domain", "shop.example.com", "--ingress", "loopback",
		"--publish", "9000:7000/tcp", "--publish", "9000:7000/udp")
	check(false, "forj deploy --publish none --no-interaction --verbose --host USER@HOST", "--no-interaction", "--verbose", "--publish", "none")
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := (targets.Config{}).Save("production", targets.Target{Host: "ops@host", Domain: "shop.example.com"}); err != nil {
		t.Fatal(err)
	}
	check(false, "forj deploy --target production")
	check(false, "forj deploy --target production --no-interaction", "--no-interaction")
	check(false, "forj deploy --target production --publish none --no-interaction", "--publish", "none", "--no-interaction")
	check(false, "forj deploy --target production --publish 8000:3000", "--publish", "8000:3000")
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
	publish := []string{"9001:3000", "9000:3000", "9002:3000/udp", "9003:invoices:3000"}
	if err := (targets.Config{}).Save("production", targets.Target{Host: "ops@host", Domain: "shop.example.com", Publish: publish}); err != nil {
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
	if err := os.Remove("deploy.yaml"); err != nil {
		t.Fatal(err)
	}
	if err := (targets.Config{}).Save("production", targets.Target{Host: "ops@host", Publish: publish}); err != nil {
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

// TestPreviewTrafficImpact distinguishes file-only overrides from the explicit instruction to withdraw one.
func TestPreviewTrafficImpact(t *testing.T) {
	writePreviewFixture(t, "cli, web_api")
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(deploymentDir+"/app.env", []byte("APP_DEBUG=0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ body, want, avoid string }{
		{"services: {app: {env_file: app.env}}", "a Compose override is active. Replacing the App can interrupt requests", "Eligible"},
		{"", "Handoff    Eligible", "a Compose override is active"},
	} {
		if err := os.WriteFile(deploymentDir+"/compose.override.yaml", []byte(tc.body), 0600); err != nil {
			t.Fatal(err)
		}
		out := deploymentPreviewOutput(t, "--domain", "shop.example.com")
		if !strings.Contains(out, tc.want) || strings.Contains(out, tc.avoid) {
			t.Fatal(out)
		}
	}
}

// TestOverrideTrafficWarning checks that a saved override warns before replacing the App, even from a fresh checkout.
func TestOverrideTrafficWarning(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(deploymentDir+"/compose.override.yaml", []byte("services: {}"), 0600); err != nil {
		t.Fatal(err)
	}
	original := deploymentProgress
	t.Cleanup(func() { deploymentProgress = original })
	var out strings.Builder
	deploymentProgress = console.New(console.Config{Stdout: &out, Stderr: &out})
	stack := handoffStack()
	active := deploymentRelease{Domain: stack.Domain}
	next := deploymentRelease{Inputs: fixtureReleaseInputs(t)}
	stop := errors.New("stop before starting Compose")
	err := stack.activateRouted(t.Context(), nil, active, next, false, func([]serviceImage, *exec.Cmd) error {
		if !strings.Contains(out.String(), "a Compose override is active. Replacing the App can interrupt requests") {
			t.Errorf("no explanation before activation: %q", out.String())
		}
		return stop
	})
	if !errors.Is(err, stop) {
		t.Fatalf("unexpected activation outcome: %v", err)
	}
}

// TestDeploymentManagedPreview keeps shared routing offline and rejects retired ingress modes.
func TestDeploymentManagedPreview(t *testing.T) {
	writePreviewFixture(t, "cli, web_api")
	output := deploymentPreviewOutput(t, "--domain", "shop.example.com")
	if !strings.Contains(output, "https://shop.example.com (ports 80 and 443)") || strings.Count(output, "GoForj Ingress") != 1 {
		t.Fatal(output)
	}
	if err := (targets.Config{}).Save("production", targets.Target{Host: "deploy@host", Domain: "shop.example.com", Ingress: "loopback"}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile("deploy.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var report deploymentPreview
	raw := deploymentPreviewOutput(t, "--json")
	if err := json.Unmarshal([]byte(raw), &report); err != nil || !report.SavedTarget || report.Ingress != "loopback" || report.Domain != "shop.example.com" || report.Host != "deploy@host" {
		t.Fatal(raw, err)
	}
	after, err := os.ReadFile("deploy.yaml")
	if err != nil || string(before) != string(after) {
		t.Fatalf("preview changed shared destinations: %v", err)
	}
	if output := deploymentPreviewOutput(t); !strings.Contains(output, "Saved in   deploy.yaml") || !strings.Contains(output, "forj deploy:status --target production") {
		t.Fatal(output)
	}
	for _, mode := range []string{"native", "pooled"} {
		if err := (&Cmd{DryRun: true, Ingress: mode}).Run(t.Context()); err == nil || !strings.Contains(err.Error(), "loopback or external") {
			t.Fatalf("accepted retired mode %s: %v", mode, err)
		}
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
	if err := (targets.Config{}).Save("production", targets.Target{Host: "saved@host", Ingress: "external"}); err != nil {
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

// TestDeploymentMissingPassword protects host settings materialized into a temporary workspace.
func TestDeploymentMissingPassword(t *testing.T) {
	const key = "FORJ_APP_APP_DB_PASSWORD"
	for _, source := range []string{"bundle", "new", "restored"} {
		t.Run(source, func(t *testing.T) {
			writePreviewFixture(t, "cli, web_api, database_postgres, docker")
			work := &releaseWork{dir: t.TempDir()}
			manifest := deploymentHeader + "password: " + compose.FileValue(key) + "\n"
			env := "APP_NAME=shop\n"
			if source == "restored" {
				env += key + "=restored\n"
			}
			if source != "new" {
				if err := os.WriteFile(filepath.Join(work.dir, "compose.yaml"), []byte(manifest), 0600); err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(work.dir, ".env")
			if err := os.WriteFile(path, []byte(env), 0600); err != nil {
				t.Fatal(err)
			}
			plan, err := planTarget("production", work)
			switch source {
			case "new":
				if err != nil || plan.newPasswordKeys["database_app"] != key {
					t.Fatalf("expected a new database check: %v", err)
				}
			case "restored":
				if err != nil || len(plan.newPasswordKeys) != 0 {
					t.Fatalf("unexpected password generation: %v", err)
				}
			default:
				if err == nil || !strings.Contains(err.Error(), "Restore "+key) {
					t.Fatalf("expected password recovery: %v", err)
				}
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != env {
				t.Fatalf("planning changed settings: %v", err)
			}
			if _, err := os.Stat(deploymentDir); !os.IsNotExist(err) {
				t.Fatalf("planning wrote checkout state: %v", err)
			}
		})
	}
}

// TestDeploymentPasswordChange keeps a mid-build edit from bypassing the planned volume check.
func TestDeploymentPasswordChange(t *testing.T) {
	writePreviewFixture(t, "cli, web_api, database_postgres, docker")
	work := &releaseWork{dir: t.TempDir()}
	path := filepath.Join(work.dir, ".env")
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("APP_NAME=shop\n")
	first, err := planTarget("production", work)
	if err != nil || len(first.newPasswordKeys) != 1 {
		t.Fatalf("missing new database password check: %v", err)
	}
	write("FORJ_APP_APP_DB_PASSWORD=fixture\n")
	plan, err := planTarget("production", work)
	if err != nil {
		t.Fatal(err)
	}
	write("APP_NAME=shop\n")
	if err := plan.render(); err == nil || !strings.Contains(err.Error(), "changed during the build") {
		t.Fatalf("expected a changed credential warning: %v", err)
	}
	if _, err := os.Stat(filepath.Join(work.dir, "compose.yaml")); !os.IsNotExist(err) {
		t.Fatalf("published after an unexpected change: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := plan.checkDatabasePasswords(""); !os.IsNotExist(err) {
		t.Fatalf("ignored missing production file: %v", err)
	}
	if err := plan.ensureCredentials(work.dir); !os.IsNotExist(err) {
		t.Fatalf("generated a password for a missing file: %v", err)
	}
}

// TestDeploymentMissingEnvironment requires recovery for a portable bundle that lost its settings.
func TestDeploymentMissingEnvironment(t *testing.T) {
	writePreviewFixture(t, "cli, web_api")
	work := &releaseWork{dir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(work.dir, "forj.deploy.yml"), []byte(deploymentHeader), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := planTarget("production", work); err == nil || !strings.Contains(err.Error(), "Restore "+filepath.Join(work.dir, ".env")) {
		t.Fatalf("missing recovery hint: %v", err)
	}
	if _, err := os.Stat(filepath.Join(work.dir, ".env")); !os.IsNotExist(err) {
		t.Fatalf("regenerated missing credentials: %v", err)
	}
}

// TestDeploymentUnreadableEnvironment prevents filesystem errors from looking like a new deployment.
func TestDeploymentUnreadableEnvironment(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Symlink("deploy", "deploy"); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if create, err := needsEnvironment(deploymentDir); err == nil || create {
		t.Fatalf("initialized through unreadable deploy directory: %v", err)
	}
}

// TestDeploymentEnvironmentChanges catches a file appearing or disappearing during a build.
func TestDeploymentEnvironmentChanges(t *testing.T) {
	writePreviewFixture(t, "cli, web_api")
	work := &releaseWork{dir: t.TempDir()}
	if output := deploymentPreviewOutput(t); !strings.Contains(output, "keeps settings on the deployment host") {
		t.Fatal(output)
	}
	first, err := planTarget("production", work)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(work.dir, ".env")
	if err := os.WriteFile(path, []byte("APP_KEY=fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := first.render(); err == nil || !strings.Contains(err.Error(), "changed during the build") {
		t.Fatal(err)
	}
	repeat, err := planTarget("production", work)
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

// TestDeploymentHostDatabasePasswords applies recovery rules to host settings in a fresh checkout.
func TestDeploymentHostDatabasePasswords(t *testing.T) {
	for _, restored := range []bool{false, true} {
		t.Run(map[bool]string{false: "missing", true: "restored"}[restored], func(t *testing.T) {
			h := fakeHost(t, "")
			if err := os.WriteFile(".goforj.yml", []byte("project_name: shop\nrender:\n  components: [cli, web_api, database_postgres, docker]\n"), 0600); err != nil {
				t.Fatal(err)
			}
			h.record.Environment = []byte("APP_KEY=fixture\n")
			if restored {
				h.record.Environment = append(h.record.Environment, []byte("FORJ_APP_APP_DB_PASSWORD=original\n")...)
			}
			h.record.History.Active.Manifest = deploymentHeader + "password: " + compose.FileValue("FORJ_APP_APP_DB_PASSWORD") + "\n"
			if err := h.workingFiles(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := h.work.close(); err != nil {
					t.Error(err)
				}
			})
			plan, err := planTarget("production", h.work)
			if restored {
				if err != nil || len(plan.newPasswordKeys) != 0 {
					t.Fatalf("restored host password replaced: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "Restore FORJ_APP_APP_DB_PASSWORD") {
				t.Fatalf("host password recovery skipped: %v", err)
			}
			if _, err := os.Stat(deploymentDir); !os.IsNotExist(err) {
				t.Fatalf("host planning wrote checkout secrets: %v", err)
			}
		})
	}
}

// TestPreviewTargetEnvironmentFile keeps explicit settings independent of stale bundle credentials.
func TestPreviewTargetEnvironmentFile(t *testing.T) {
	for _, external := range []bool{false, true} {
		t.Run(map[bool]string{false: "compose", true: "external"}[external], func(t *testing.T) {
			writePreviewFixture(t, "cli, web_api, database_postgres, docker, cache")
			dir := filepath.Join("deploy", "staging")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			for name, body := range map[string]string{
				".env":                  "DB_HOST=stale.private\nFORJ_VOLUME_DATABASE_APP=invalid\n",
				"compose.yaml":          deploymentHeader + "password: " + compose.FileValue("FORJ_APP_APP_DB_PASSWORD") + "\n",
				"forj.deploy.yml":       deploymentHeader,
				"compose.override.yaml": "services: {}\n",
			} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			const input = "settings with spaces.env"
			contents := "APP_KEY=synthetic-private\n"
			if external {
				contents += "DB_HOST=db.private\nDB_PORT=5432\nDB_DATABASE=private\nDB_USERNAME=private-owner\nDB_PASSWORD=private-password\n"
			}
			if err := os.WriteFile(input, []byte(contents), 0600); err != nil {
				t.Fatal(err)
			}
			plan, err := (Cmd{Target: "staging", EnvFile: input}).previewPlan(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			wantOwner := "compose"
			if external {
				wantOwner = "external"
			}
			if got := plan.previewApp("app").DatabaseOwner; got != wantOwner || len(plan.volumeIDs) != 0 {
				t.Fatalf("unexpected ownership %q or inherited volume IDs %v", got, plan.volumeIDs)
			}
			if (len(plan.newPasswordKeys) != 0) == external {
				t.Fatalf("unexpected generated database passwords %v", plan.newPasswordKeys)
			}
			plan.Domain = "staging.example.com"
			if hint := plan.savedRouteHint(); !strings.Contains(hint, "deploy:unroute --target staging") {
				t.Fatal(hint)
			}
			var human, machine strings.Builder
			cmd := Cmd{Target: "staging", EnvFile: input}
			if err := plan.preview(&human, cmd, cmd.deployCommand(), false); err != nil {
				t.Fatal(err)
			}
			cmd.JSON = true
			if err := plan.preview(&machine, cmd, cmd.deployCommand(), false); err != nil {
				t.Fatal(err)
			}
			for _, secret := range []string{"db.private", "private-owner", "private-password", "synthetic-private", "stale.private"} {
				if strings.Contains(human.String()+machine.String(), secret) {
					t.Errorf("preview disclosed %q", secret)
				}
			}
			for _, want := range []string{"forj use staging about", filepath.Join(dir, "compose.override.yaml"), "--env-file 'settings with spaces.env'", "supplied settings file"} {
				if !strings.Contains(human.String(), want) {
					t.Errorf("missing %q in %s", want, human.String())
				}
			}
			if got, err := os.ReadFile(input); err != nil || string(got) != contents {
				t.Fatalf("changed input settings %v", err)
			}
			if err := os.Remove(filepath.Join(dir, ".env")); err != nil {
				t.Fatal(err)
			}
			if _, err := (Cmd{Target: "staging", EnvFile: input}).previewPlan(t.Context()); err != nil {
				t.Fatalf("explicit settings depended on bundle credentials %v", err)
			}
		})
	}
}

// TestPreviewTargetInvalidEnvironmentFile rejects missing, empty and nonregular explicit inputs offline.
func TestPreviewTargetInvalidEnvironmentFile(t *testing.T) {
	writePreviewFixture(t, "cli, web_api, database_postgres, docker")
	for _, name := range []string{"missing.env", "empty.env", "directory.env", "linked.env"} {
		switch name {
		case "empty.env":
			if err := os.WriteFile(name, nil, 0600); err != nil {
				t.Fatal(err)
			}
		case "directory.env":
			if err := os.Mkdir(name, 0700); err != nil {
				t.Fatal(err)
			}
		case "linked.env":
			if err := os.Symlink("empty.env", name); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := (Cmd{Target: "production", EnvFile: name}).previewPlan(t.Context()); err == nil || !strings.Contains(err.Error(), name) {
			t.Fatalf("expected an input error for %q, got %v", name, err)
		}
	}
	if err := os.WriteFile("invalid.env", []byte("DB_HOST=synthetic-secret\nDB_PORT=not-a-port\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := (Cmd{Target: "production", EnvFile: "invalid.env"}).previewPlan(t.Context()); err == nil || !strings.Contains(err.Error(), "DB_PORT") || strings.Contains(err.Error(), "synthetic-secret") {
		t.Fatalf("expected a redacted database validation error, got %v", err)
	}
}

// TestDeploymentPreviewCommandQuoting preserves literal operator paths in a repeatable command.
func TestDeploymentPreviewCommandQuoting(t *testing.T) {
	cmd := Cmd{Target: "staging", EnvFile: "ops/it's $(touch unwanted).env", JSON: true, DryRun: true}
	want := "forj deploy --target staging --env-file 'ops/it'\"'\"'s $(touch unwanted).env' --json"
	if got := cmd.deployCommand(); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	cmd.EnvFile = "--settings.env"
	if got := cmd.deployCommand(); !strings.Contains(got, "--env-file=--settings.env") {
		t.Fatalf("ambiguous leading flag in %q", got)
	}
}

// TestDeploymentPreviewExplicitEnvironment exercises settings validation through the offline command path.
func TestDeploymentPreviewExplicitEnvironment(t *testing.T) {
	writePreviewFixture(t, "cli, web_api, database_postgres, docker")
	const path = "operator settings.env"
	contents := "DB_HOST=secret.host\nDB_PORT=5432\nDB_DATABASE=private\nDB_USERNAME=private\nDB_PASSWORD=synthetic-secret\n"
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	out := deploymentPreviewOutput(t, "--target", "staging", "--host", "ops@host", "--env-file", path)
	if !strings.Contains(out, "postgres (external)") || !strings.Contains(out, "--env-file 'operator settings.env'") || strings.Contains(out, "synthetic-secret") || strings.Contains(out, "secret.host") {
		t.Fatal(out)
	}
	if err := (&Cmd{DryRun: true, EnvFile: "missing.env"}).Run(t.Context()); err == nil || !strings.Contains(err.Error(), "missing.env") {
		t.Fatalf("ignored missing explicit settings %v", err)
	}
	files, err := os.ReadDir(".")
	if err != nil || len(files) != 2 {
		t.Fatalf("offline preview wrote files %v %v", files, err)
	}
}

// TestContextPreview preserves the exact deployment destination in scripts and printed suggestions.
func TestContextPreview(t *testing.T) {
	writePreviewFixture(t, "cli, web_api")
	t.Setenv("DOCKER_CONTEXT", "developer")
	if err := (targets.Config{}).Save("staging", targets.Target{Context: "shared"}); err != nil {
		t.Fatal(err)
	}
	var report deploymentPreview
	raw := deploymentPreviewOutput(t, "--json")
	if err := json.Unmarshal([]byte(raw), &report); err != nil || report.Host != "" || report.Context != "shared" || report.Target != "staging" {
		t.Fatalf("context preview: %s (%v)", raw, err)
	}
	verify := func() {
		t.Helper()
		human := deploymentPreviewOutput(t, "--no-interaction")
		_, after, ok := strings.Cut(human, "To deploy, run\n  forj ")
		if !ok {
			t.Fatalf("missing suggestion: %s", human)
		}
		var cmd Cmd
		if _, err := commandtest.Parse(t.Context(), strings.Fields(after), &cmd); err != nil || cmd.Target != "staging" || !cmd.NoInteraction || cmd.DryRun {
			t.Fatalf("suggested command cannot run unattended: %s (%v)", human, err)
		}
	}
	verify()
	if err := (targets.Config{}).Save("production", targets.Target{Host: "deploy@live"}); err != nil {
		t.Fatal(err)
	}
	if err := targets.Select(targets.Selection{Name: "staging", Project: "app-24-hours-staging", Context: "shared", Daemon: "id"}); err != nil {
		t.Fatal(err)
	}
	verify()
}
