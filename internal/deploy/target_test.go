package deploy

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"goforj.dev/console"
	"goforj.dev/internal/compose"
	"goforj.dev/internal/deploy/targets"
)

// TestRoutingWithdrawal keeps stale checkout defaults from reopening a route
// across private releases, while allowing an explicit restore of either protocol.
func TestRoutingWithdrawal(t *testing.T) {
	const domain = "shop.example.com"
	ports := []string{"9000:app:3000/tcp", "9000:app:3000/udp"}
	d := destination{name: "production", configured: true, shared: targets.Target{Context: "fixture", Domain: domain, Publish: ports}}
	var record hostRecord
	deploy := func(c Cmd, wantDomain string, wantPorts []string) {
		t.Helper()
		if err := d.configure(&c); err != nil {
			t.Fatal(err)
		}
		if err := d.resolveRouting(&c, record); err != nil {
			t.Fatal(err)
		}
		if c.Domain != wantDomain || !slices.Equal(c.Publish, wantPorts) {
			t.Fatalf("resolved domain %q, ports %v, want %q and %v", c.Domain, c.Publish, wantDomain, wantPorts)
		}
		listeners, err := parseDeploymentListeners(c.Publish, []string{"app"})
		if err != nil {
			t.Fatal(err)
		}
		record.Pending = &pendingRelease{
			Release:       deploymentRelease{Domain: c.Domain, Publish: listeners.spec(), Ingress: c.Ingress},
			WithdrawPorts: slices.Equal(c.Publish, []string{"none"}),
		}
		record.promote()
	}
	deploy(Cmd{}, domain, ports)
	record.Withdrawn = true
	deploy(Cmd{}, "", ports)
	deploy(Cmd{Publish: ports[:1]}, "", ports[:1])
	deploy(Cmd{}, "", ports[:1])
	deploy(Cmd{Publish: []string{"none"}}, "", []string{"none"})
	for range 2 {
		deploy(Cmd{}, "", nil)
	}
	deploy(Cmd{Domain: domain}, domain, nil)
	deploy(Cmd{}, domain, nil)
	record.Withdrawn = true
	deploy(Cmd{Publish: []string{"8100:3100/udp"}}, "", []string{"8100:3100/udp"})
	deploy(Cmd{}, "", []string{"8100:app:3100/udp"})
	deploy(Cmd{Publish: ports}, "", ports)
	deploy(Cmd{Ingress: "external"}, "", ports)
	deploy(Cmd{}, "", ports)
}

// TestPendingPortDefaults resumes an interrupted withdrawal before using shared mappings.
func TestPendingPortDefaults(t *testing.T) {
	d := destination{shared: targets.Target{Publish: []string{"9000:3000/tcp"}}}
	record := hostRecord{Pending: &pendingRelease{WithdrawPorts: true}}
	var c Cmd
	if err := d.resolveRouting(&c, record); err != nil || !slices.Equal(c.Publish, []string{"none"}) {
		t.Fatalf("pending removal: %v, %v", c.Publish, err)
	}
}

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
		{Cmd{Target: "production"}, true, false, `Checking production · Docker context "studio"`},
		{Cmd{Host: "ops@lab"}, false, false, "Checking ops@lab"},
		{Cmd{Target: "production", Host: "ops@lab"}, true, false, "Checking production · ops@lab"},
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

// TestDeploymentUploadProgress presents the effective destination and the
// uncached build count without disclosing the operator's working directory.
func TestDeploymentUploadProgress(t *testing.T) {
	var out strings.Builder
	original := deploymentProgress
	t.Cleanup(func() { deploymentProgress = original })
	deploymentProgress = console.New(console.Config{Stdout: &out, Stderr: &out})
	release := deploymentRelease{Project: "shop-production"}
	release.work = &releaseWork{dir: "private-workspace"}
	release.reportUpload(2, 3, 3<<19, 23<<20)
	if got := out.String(); !strings.Contains(got, "Sending build 2 of 3 to shop-production · 1.5 of 23.0 MiB") || strings.Contains(got, release.work.dir) {
		t.Fatal(got)
	}
}

// TestDeploymentListenerTarget reads the running release from the host in a fresh checkout.
func TestDeploymentListenerTarget(t *testing.T) {
	h := fakeHost(t, "")
	h.record.History.Active.Domain = "shop.example.com"
	h.record.History.Active.Publish = "9000:app:3000/tcp"
	for image := range h.record.Artifacts {
		h.record.History.Active.Manifest += "  forj-ports:\n    build: ./" + image + "\n"
	}
	writeFakeHost(t, h)
	fresh := t.TempDir()
	for _, name := range []string{".goforj.yml", "deploy.yaml"} {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(fresh, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(fresh)
	_, loaded, err := openDeployment(t.Context(), "production")
	if err != nil {
		t.Fatal(err)
	}
	target := loaded.pinnedTarget()
	if target.Project != "shop-production" || target.Domain != "shop.example.com" || target.Publish != "9000:app:3000/tcp" || loaded.record.History.Active.ID != h.record.History.Active.ID {
		t.Fatalf("fresh checkout lost host release: %+v", loaded.record)
	}
	for _, path := range []string{"deploy", "_data"} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("host inspection created checkout state at %s: %v", path, err)
		}
	}
}

// TestVerifyDeploymentTarget refuses to reinterpret a custom Compose binding as host-managed state.
func TestVerifyDeploymentTarget(t *testing.T) {
	writePreviewFixture(t, "cli, web_api")
	t.Setenv("FORJ_CONFIG_DIR", t.TempDir())
	t.Setenv("CI", "true")
	if err := os.MkdirAll("deploy", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("deploy/production.yml", []byte("project: custom\nfiles: [compose.yaml]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := openDeployment(t.Context(), "production"); err == nil || !strings.Contains(err.Error(), "custom Compose binding") {
		t.Fatalf("custom binding was accepted as a managed target: %v", err)
	}
	if err := (&StatusCmd{Target: "production"}).Run(t.Context()); err == nil || !strings.Contains(err.Error(), "forj use production ps") {
		t.Fatalf("missing custom binding advice: %v", err)
	}
	if err := (&Cmd{Target: "production", DryRun: true}).Run(t.Context()); err == nil || !strings.Contains(err.Error(), "forj use production deploy --help") {
		t.Fatalf("missing custom deployment advice: %v", err)
	}
}

// TestDeploymentConfiguredProvisionRequiresExplicitHost prevents a shared destination from authorizing installation.
func TestDeploymentConfiguredProvisionRequiresExplicitHost(t *testing.T) {
	for _, tc := range []struct {
		name string
		cmd  Cmd
		want string
	}{
		{"saved host", Cmd{Provision: true}, "specify --host"},
		{"explicit host", Cmd{Provision: true, Host: "ops@lab"}, ""},
		{"grant without provision", Cmd{Host: "ops@lab", GrantDockerAccess: true}, "requires --provision"},
		{"another host", Cmd{Provision: true, Host: "ops@another"}, "conflicts"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := destination{name: "production", configured: true, shared: targets.Target{Host: "ops@lab"}}
			err := d.configure(&tc.cmd)
			if (err != nil) != (tc.want != "") || err != nil && !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
		})
	}
}

// TestProvisionSelectedDaemon ensures that a moved SSH alias cannot authorize
// package installation on a different host before the deployment checks its pin.
func TestProvisionSelectedDaemon(t *testing.T) {
	for _, tc := range []struct {
		name, daemon, want string
		install            bool
	}{
		{"changed", "previous", "Docker daemon changed", false},
		{"verified", "prod", "Docker setup changed since inspection", true},
		{"unselected", "", "Docker setup changed since inspection", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := fakeHost(t, `"compose version") echo 2.26.0 ;;`)
			const host = "ops@fixture"
			if err := os.WriteFile("deploy.yaml", []byte("targets:\n  production:\n    host: "+host+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if tc.daemon != "" {
				if err := targets.Select(targets.Selection{Name: h.name, Project: h.project, Host: host, Daemon: tc.daemon}); err != nil {
					t.Fatal(err)
				}
			}
			// Record a real installation request but stop before executing its script.
			const ssh = `#!/bin/sh
/bin/cat >/dev/null
case "$*" in
  *"sudo -n sh -s -- keep docker-compose-plugin") echo install >installed; exit 75 ;;
  *) echo 'docker-compose-plugin debian 13 x86_64 1000' ;;
esac
`
			if err := os.WriteFile("ssh", []byte(ssh), 0700); err != nil {
				t.Fatal(err)
			}
			cmd := Cmd{Target: h.name, Host: host, Provision: true, NoInteraction: true}
			err := cmd.Run(t.Context())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("want %q, got %v", tc.want, err)
			}
			if _, err := os.Stat("installed"); (err == nil) != tc.install || err != nil && !os.IsNotExist(err) {
				t.Fatalf("expected installation request %t, got %v", tc.install, err)
			}
		})
	}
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
		{deploymentTarget{}, Cmd{Ingress: "native"}, "--ingress must be"},
		{deploymentTarget{}, Cmd{Ingress: "pooled"}, "--ingress must be"},
		{deploymentTarget{Domain: "not a domain"}, Cmd{}, "DNS name"},
		{deploymentTarget{Host: "not a host"}, Cmd{}, "SSH host"},
	} {
		if err := tc.cmd.resolveTarget(tc.saved); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("expected %q, got %v", tc.want, err)
		}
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

// TestDeploymentRejectsChangedDaemon stops before opening state when an active selection's daemon changes.
func TestDeploymentRejectsChangedDaemon(t *testing.T) {
	fakeHost(t, "")
	if err := targets.Select(targets.Selection{Name: "production", Project: "shop-production", Context: "fixture", Daemon: "saved"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := openDeployment(t.Context(), ""); err == nil || !strings.Contains(err.Error(), "Docker daemon changed") {
		t.Fatalf("changed selection destination: %v", err)
	}
	calls, err := os.ReadFile("docker.log")
	if err != nil || strings.Contains(string(calls), "volume") {
		t.Fatalf("changed selection accessed host state: %s, %v", calls, err)
	}
}

// TestDeploymentRejectsChangedSelectionDestination requires reselection before a shared target moves hosts.
func TestDeploymentRejectsChangedSelectionDestination(t *testing.T) {
	fakeHost(t, "")
	if err := targets.Select(targets.Selection{Name: "production", Project: "shop-production", Context: "fixture", Daemon: "prod"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("deploy.yaml", []byte("targets:\n  production:\n    context: another\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := openDeployment(t.Context(), ""); err == nil || !strings.Contains(err.Error(), "destination for production changed") {
		t.Fatalf("changed shared transport: %v", err)
	}
	if _, err := os.Stat("docker.log"); !os.IsNotExist(err) {
		t.Fatalf("changed shared transport accessed Docker: %v", err)
	}
}

// TestDeploymentRejectsCopiedHostState refuses a host record copied to another daemon before builds or locks.
func TestDeploymentRejectsCopiedHostState(t *testing.T) {
	fakeHost(t, `"compose version") echo 2.26.0 ;;`)
	t.Setenv("FORJ_FAKE_DAEMON", "other")
	cmd := Cmd{Target: "production", NoInteraction: true}
	if err := cmd.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "deployment state does not match this Docker daemon") {
		t.Fatalf("copied host record: %v", err)
	}
	calls, err := os.ReadFile("docker.log")
	if err != nil || strings.Contains(string(calls), "volume create") || strings.Contains(string(calls), "compose --project-name") {
		t.Fatalf("copied host state caused writes: %s, %v", calls, err)
	}
	if _, err := os.Stat("deploy"); !os.IsNotExist(err) {
		t.Fatalf("copied host state created checkout artifacts: %v", err)
	}
}

// TestVolumeRecoveryTarget keeps a stale staging volume from directing an
// operator to the production bundle or another checkout's private settings.
func TestVolumeRecoveryTarget(t *testing.T) {
	stack := newDeploymentStack("shop-stage-east")
	stack.work = &releaseWork{target: "stage-east"}
	plan := deploymentPlan{deploymentStack: &stack, createEnv: true}
	err := plan.checkVolumeCredentials("app-data", "")
	if err == nil || !strings.Contains(err.Error(), "stage-east") || !strings.Contains(err.Error(), "--env-file") || strings.Contains(err.Error(), "production") {
		t.Fatalf("expected recovery with the original staging credentials, got %v", err)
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
