package deploy

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"goforj.dev/console"
	"goforj.dev/internal/compose"
)

// TestDeploymentDestinationProgress covers the local, explicit and SSH setup paths.
func TestDeploymentDestinationProgress(t *testing.T) {
	ctx := compose.WithDockerContext(t.Context(), "studio")
	var out strings.Builder
	original := deploymentProgress
	t.Cleanup(func() { deploymentProgress = original })
	deploymentProgress = console.New(console.Config{Stdout: &out, Stderr: &out})
	for _, tc := range []struct {
		cmd           Cmd
		saved, guided bool
		want          string
	}{
		{Cmd{}, false, true, `Checking Docker context "studio"`},
		{Cmd{}, true, false, `Checking Docker context "studio" from deploy/production.yml`},
		{Cmd{Host: "ops@lab"}, false, false, "Checking ops@lab"},
		{Cmd{Host: "ops@lab"}, true, false, "Checking ops@lab from deploy/production.yml"},
		{Cmd{Host: "ops@lab"}, false, true, ""},
		{Cmd{Host: "ops@lab", Provision: true}, false, false, ""},
	} {
		out.Reset()
		tc.cmd.reportDestination(ctx, tc.saved, tc.guided)
		if got := out.String(); !strings.Contains(got, tc.want) || (tc.want == "") != (got == "") {
			t.Errorf("expected %q in %q", tc.want, got)
		}
	}
}

// TestDeploymentListenerTarget requires a successful deployment and verifies live identity on every check.
func TestDeploymentListenerTarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	for _, path := range []string{deploymentDir, "_data/forj"} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0700); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want string) {
		t.Helper()
		err := verifyListenerTarget(t.Context())
		if (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Fatalf("expected %q, got %v", want, err)
		}
	}
	write("docker", `#!/bin/sh
test "$*" = "--host ssh://deploy@host info --format {{.ID}}" || exit 2
echo "Docker warning" >&2
if test "$DAEMON" = fail; then echo "host offline" >&2; exit 1; fi
echo "$DAEMON"
`)
	write(deploymentDir+"/.env", "")
	check("no matching release")
	write(deploymentDir+".yml", "custom")
	write(".goforj.yml", "project_name: shop\n")
	check("user-owned")
	if err := (&StatusCmd{}).Run(t.Context()); err == nil || !strings.Contains(err.Error(), "forj use production ps") || strings.Contains(err.Error(), "use production deploy") {
		t.Fatalf("expected read-only status advice, got %v", err)
	}
	if err := (&Cmd{DryRun: true}).Run(t.Context()); err == nil || !strings.Contains(err.Error(), "forj use production deploy") {
		t.Fatalf("missing custom binding advice: %v", err)
	}
	stack := newDeploymentStack("shop")
	bind := func(host string) {
		t.Helper()
		if err := stack.bindSource(host); err != nil {
			t.Fatal(err)
		}
	}
	bind("bad host")
	write(releaseHistoryPath, "{")
	check("read " + releaseHistoryPath)
	write(releaseHistoryPath, `{"Active":{"Project":"shop","Daemon":"prod"}}`)
	check("SSH host")
	bind("deploy@host")
	for daemon, want := range map[string]string{"prod": "", "other": "differs", "": "differs", "fail": "host offline"} {
		t.Setenv("DAEMON", daemon)
		check(want)
	}
}

// TestVerifyDeploymentTarget keeps history-free bundles usable and detects changed source targets.
func TestVerifyDeploymentTarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	if err := os.MkdirAll("_data/forj", 0700); err != nil {
		t.Fatal(err)
	}
	check := func(want string) {
		t.Helper()
		_, err := verifyTarget(t.Context(), compose.Binding{Project: "shop", Host: "deploy@host"}, "ps")
		if (want != "") != (err != nil) || err != nil && !strings.Contains(err.Error(), want) {
			t.Fatalf("expected %q, got %v", want, err)
		}
	}
	check("")
	managed := compose.Binding{Project: "shop", Domain: "shop.example.com"}
	if _, err := verifyTarget(t.Context(), managed, "up"); err == nil || !strings.Contains(err.Error(), "no matching release") {
		t.Fatalf("missing managed history for up: %v", err)
	}
	for data, want := range map[string]string{
		"{": "read " + releaseHistoryPath,
		`{"Active":{"Project":"elsewhere","Daemon":"prod"}}`: "no matching release",
	} {
		if err := os.WriteFile(releaseHistoryPath, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		check(want)
	}
	if err := (deploymentHistory{}).record(deploymentRelease{Project: "shop", Daemon: "prod"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("docker", []byte("#!/bin/sh\necho \"$DAEMON\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DAEMON", "prod")
	check("")
	managed.Host = "deploy@host"
	if _, err := verifyTarget(t.Context(), managed, "up"); err == nil || !strings.Contains(err.Error(), "does not match the managed route") {
		t.Fatalf("unrelated release accepted for managed up: %v", err)
	}
	if _, err := verifyTarget(t.Context(), managed, "logs"); err != nil {
		t.Fatalf("logs should still be available: %v", err)
	}
	t.Setenv("DAEMON", "staging")
	check("Check the SSH destination deploy@host")
}

// TestDeploymentResolveTarget shows the recovery action for incompatible saved routing modes.
func TestDeploymentResolveTarget(t *testing.T) {
	for _, tc := range []struct {
		saved deploymentTarget
		cmd   Cmd
		want  string
	}{
		{deploymentTarget{Domain: "old.example.com"}, Cmd{Ingress: "external"}, "forj deploy:unroute"},
		{deploymentTarget{Ingress: "external"}, Cmd{Domain: "new.example.com"}, "--ingress loopback"},
		{deploymentTarget{}, Cmd{Ingress: "native"}, "--domain"},
		{deploymentTarget{Ingress: "native"}, Cmd{}, "--domain"},
		{deploymentTarget{}, Cmd{Ingress: "pooled"}, "--ingress pooled requires a managed domain"},
		{deploymentTarget{Ingress: "pooled"}, Cmd{}, "--domain"},
		{deploymentTarget{Domain: "not a domain"}, Cmd{}, "DNS name"},
		{deploymentTarget{Host: "not a host"}, Cmd{}, "SSH host"},
	} {
		if err := tc.cmd.resolveTarget(tc.saved); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("expected %q, got %v", tc.want, err)
		}
	}
	t.Setenv("FORJ_INGRESS_IMAGE", "local:custom")
	if err := new(Cmd).resolveTarget(deploymentTarget{Ingress: "pooled", Domain: "shop.example.com"}); err == nil || !strings.Contains(err.Error(), "unset FORJ_INGRESS_IMAGE") {
		t.Fatalf("expected conflicting proxy choice, got %v", err)
	}
	cmd := Cmd{Host: "explicit@host", Ingress: "loopback", Domain: "New.Example.Com."}
	if err := cmd.resolveTarget(deploymentTarget{Host: "saved@host", Ingress: "external"}); err != nil || cmd.Domain != "new.example.com" || cmd.Host != "explicit@host" || cmd.Ingress != "loopback" {
		t.Fatalf("explicit target was lost: %+v %v", cmd, err)
	}
}

// TestDeploymentUnavailableTarget makes the next step specific to the saved destination.
func TestDeploymentUnavailableTarget(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	target := deploymentTarget{Project: "shop"}
	release := deploymentRelease{Project: "shop", Daemon: "expected"}
	if _, err := target.verifiedDocker(t.Context(), release); err == nil || !strings.Contains(err.Error(), "install the Docker CLI") {
		t.Fatalf("missing CLI: %v", err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	const docker = "#!/bin/sh\necho \"$DOCKER_HOST\" >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(docker), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOCKER_HOST", "unix:///private/fixture.sock")
	t.Setenv("DOCKER_CONTEXT", "lab-2")
	for _, tc := range []struct{ host, want string }{
		{"", "both DOCKER_HOST and DOCKER_CONTEXT are set). Check docker context show and docker info"},
		{"ops@lab:2222", "forj host:provision ops@lab:2222 --dry-run"},
	} {
		target.Host = tc.host
		_, err := target.verifiedDocker(t.Context(), release)
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "fixture.sock") || strings.Contains(err.Error(), "proxy info") {
			t.Errorf("expected %q without endpoint details: %v", tc.want, err)
		}
	}
}

// TestDeploymentEngine verifies architecture mapping and isolation from a development Docker context.
func TestDeploymentEngine(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	t.Setenv("DOCKER_HOST", "unix:///development")
	t.Setenv("DOCKER_CONTEXT", "development")
	t.Setenv("COMPOSE_PROFILES", "test")
	const docker = `#!/bin/sh
test -z "$DOCKER_HOST$DOCKER_CONTEXT$COMPOSE_PROFILES" || exit 2
test "$*" = "--host ssh://deploy@host info --format {{.Architecture}} {{.ID}}" || exit 3
echo "$INFO"
`
	if err := os.WriteFile("docker", []byte(docker), 0700); err != nil {
		t.Fatal(err)
	}
	c := Cmd{Host: "deploy@host"}
	for arch, expected := range map[string]string{"amd64": "amd64", "x86_64": "amd64", "arm64": "arm64", "aarch64": "arm64"} {
		t.Setenv("INFO", arch+" daemon")
		got, err := c.inspectDocker(t.Context())
		if err != nil || got.arch != expected || got.id != "daemon" || strings.Join(got.args, " ") != "--host ssh://deploy@host" {
			t.Errorf("%s: %+v %v", arch, got, err)
		}
	}
	for info, want := range map[string]string{"arm64": "did not report", "other daemon": "unsupported Docker architecture"} {
		t.Setenv("INFO", info)
		if _, err := c.inspectDocker(t.Context()); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", info, err)
		}
	}
}

// TestDeploymentRejectsChangedDaemon stops before rendering or acquiring a lock on an unrelated server.
func TestDeploymentRejectsChangedDaemon(t *testing.T) {
	t.Setenv("DOCKER_CONTEXT", "")
	t.Setenv("DOCKER_HOST", "")
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	writePreviewFixture(t, "cli, web_api")
	for _, path := range []string{deploymentDir, "_data/forj"} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(deploymentDir+"/.env", []byte("APP_KEY=fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	const docker = `#!/bin/sh
case "$*" in
  "compose version --short") echo 2.26.0 ;;
  "context show") echo qa ;;
  "--context qa info --format {{.Architecture}} {{.ID}}") echo "amd64 other" ;;
  *) echo unexpected >unexpected; exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(os.Getenv("PATH"), "docker"), []byte(docker), 0700); err != nil {
		t.Fatal(err)
	}
	stack := newDeploymentStack("app-24-hours-production")
	if err := stack.bindSource(""); err != nil {
		t.Fatal(err)
	}
	if err := (deploymentHistory{}).record(deploymentRelease{Project: stack.Name, Daemon: "saved"}); err != nil {
		t.Fatal(err)
	}
	cmd := Cmd{NoInteraction: true}
	if err := cmd.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "Docker daemon differs") {
		t.Fatalf("changed destination: %v", err)
	}
	for _, path := range []string{deploymentDir + "/compose.yaml", "unexpected"} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("unexpected side effect at %s: %v", path, err)
		}
	}
}

// TestDeploymentExistingVolumes protects data left behind by down or a previous checkout.
func TestDeploymentExistingVolumes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	stack := newDeploymentStack("shop-production")
	plan := deploymentPlan{deploymentStack: &stack}
	args := []string{"--host", "ssh://deploy@host"}
	stack.Volumes["app-data"] = deploymentVolume{}
	stack.Volumes["database_admin"] = deploymentVolume{}
	if err := plan.checkExistingVolumes(t.Context(), args); err != nil {
		t.Fatalf("an existing environment should need no remote check: %v", err)
	}
	const docker = `#!/bin/sh
case "$*" in
  '--host ssh://deploy@host volume ls --format {{.Name}} {{.Label "com.docker.compose.volume"}}|{{.Label "dev.goforj.volume"}} --filter label=com.docker.compose.project=shop-production') rows=$LABELED ;;
  '--host ssh://deploy@host volume ls --filter name=shop-production_ --format {{.Name}}|{{.Label "dev.goforj.volume"}}') rows=$BY_NAME ;;
  *) exit 2 ;;
esac
test "$rows" != offline || exit 1
printf '%s' "$rows"
`
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(docker), 0700); err != nil {
		t.Fatal(err)
	}
	const (
		env      = "Restore deploy/production/.env"
		password = "Restore FORJ_APP_ADMIN_DB_PASSWORD"
		failed   = "check existing Docker volumes for shop-production"
	)
	for _, tc := range []struct {
		name                  string
		createEnv             bool
		labeled, byName, want string
	}{
		{"empty host", true, "", "", ""},
		{"label query failed", true, "offline", "", failed},
		{"name query failed", true, "", "offline", failed},
		{"project label", true, "shop-production_app-data", "", env},
		{"renamed project volume", true, "custom app-data", "", env},
		{"restored app without labels", true, "", "shop-production_app-data\n", env},
		{"other project and backup", true, "", "other-shop-production_app-data\nshop-production_app-data-copy", ""},
		{"new database", false, "", "", ""},
		{"database label query failed", false, "offline", "", failed},
		{"database name query failed", false, "", "offline", failed},
		{"only project label", false, "shop-production_database_admin", "", password},
		{"unrelated database", false, "existing app-data\nother database_app", "", ""},
		{"renamed database", false, "existing app-data\nrenamed database_admin", "", password},
		{"restored database without labels", false, "", "shop-production_database_admin", password},
		{"new database alongside restored app", false, "", "shop-production_app-data", ""},
		{"mixed volumes", false, "shop-production_app-data app-data", "shop-production_app-data\nshop-production_database_admin\n", password},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("LABELED", tc.labeled)
			t.Setenv("BY_NAME", tc.byName)
			plan := deploymentPlan{deploymentStack: &stack, createEnv: tc.createEnv}
			if !tc.createEnv {
				plan.newPasswordKeys = map[string]string{"database_admin": "FORJ_APP_ADMIN_DB_PASSWORD"}
			}
			err := plan.checkExistingVolumes(t.Context(), args)
			if (err == nil) != (tc.want == "") || err != nil && !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
		})
	}
}
