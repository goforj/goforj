package cli

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"goforj.dev/internal/compose"
)

// TestDeploymentOfflineHelp checks the exact commands users can run in both deployment contexts.
func TestDeploymentOfflineHelp(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PATH", t.TempDir())
	if err := os.Mkdir("deploy", 0700); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"forj.deploy.yml", "deploy/production.yml"} {
		if err := os.WriteFile(file, []byte(compose.GeneratedHeader+deploymentFixture+"host: ops@host\nmigrations: [migrate_app]\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, words := range [][]string{{"--env", "production", "d"}, {"--env=production", "help", "d"}} {
		if got := completions(nil, words, false); !slices.Equal(got, []string{"down"}) {
			t.Errorf("source completion %v: %v", words, got)
		}
	}
	if got := completions(nil, []string{"d"}, false); !slices.Equal(got, []string{"deploy", "down"}) {
		t.Errorf("bundle completion: %v", got)
	}
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{nil, []string{"ops@host", "shop-prod", "forj about", "forj app --help", "forj admin --help", "forj logs -f", "forj deploy to run migrations"}},
		{[]string{"--help"}, []string{"ops@host", "forj COMMAND", "ps", "down"}},
		{[]string{"--env=production"}, []string{"forj --env production about", "forj --env production admin --help"}},
		{[]string{"--env", "production", "-h"}, []string{"forj --env production logs -f", "Run forj deploy from the Project root"}},
		{[]string{"--env", "production", "deploy", "--help"}, []string{"rebuilds the saved bundle", "ship source changes"}},
		{[]string{"help", "ps"}, []string{"forj ps [--all]", "--format json"}},
		{[]string{"--env", "production", "logs", "--help"}, []string{"forj --env production logs", "--tail", "--since"}},
		{[]string{"deploy", "-h"}, []string{"forj deploy to run migrations"}},
		{[]string{"up", "--help"}, []string{"--wait-timeout", "forj deploy to run migrations"}},
	} {
		var out strings.Builder
		cmd, handled, err := deploymentCommand(tc.args, &out)
		if err != nil || cmd != nil || !handled {
			t.Fatalf("%v: handled=%v command=%v error=%v", tc.args, handled, cmd, err)
		}
		for _, want := range tc.want {
			if !strings.Contains(out.String(), want) {
				t.Errorf("%v missing %q in %s", tc.args, want, out.String())
			}
		}
		if len(tc.args) == 3 && tc.args[2] == "-h" && strings.Contains(out.String(), "  deploy ") {
			t.Fatalf("scoped help recommends a second way to deploy source: %s", out.String())
		}
	}
	if err := os.WriteFile("compose.yml", []byte(compose.GeneratedHeader+"services: {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"app", "--help"}, {"admin", "--help"}, {"about", "--help"}} {
		if _, handled, err := deploymentCommand(args, io.Discard); !handled || err == nil || !strings.Contains(err.Error(), "list ") {
			t.Errorf("App help should use Docker: %q %v", args, err)
		}
	}
}

// TestDeploymentHints keeps suggestions specific to the caller's context without changing App argv.
func TestDeploymentHints(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("deploy", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("deploy/production.yml", []byte(deploymentFixture), 0600); err != nil {
		t.Fatal(err)
	}
	if got := deploymentHint([]string{"--env", "production", "deploy:status"}, true); !strings.Contains(got, "--env production ps") {
		t.Fatal(got)
	}
	if err := os.WriteFile("deploy/production.yml", []byte(compose.GeneratedHeader+deploymentFixture), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args  string
		bound bool
		want  string
	}{
		{"", false, ""},
		{"deploy status", false, "Run forj deploy:status"},
		{"deploy rollback", false, "Run forj deploy:rollback"},
		{"deploy logs", false, "Run forj --env production logs -f"},
		{"deploy:log", false, "Run forj --env production logs -f"},
		{"deploy:logs", true, "Run forj logs -f"},
		{"--env staging deploy:logs", true, "Run forj --env staging logs -f"},
		{"--env=production deploy:status", true, "Run forj deploy:status from the Project root."},
		{"deploy:status", true, "Run forj ps here. Release history lives in the deploying checkout."},
		{"--env production migrate:status", true, "Preview pending migrations with forj --env production migrate --dry-run"},
		{"--env production admin custom", true, ""},
		{"deploy --host", false, ""},
		{"deploy:status", false, ""},
	} {
		if got := deploymentHint(strings.Fields(tc.args), tc.bound); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.args, got, tc.want)
		}
	}
}

// TestDeploymentHelpTarget verifies that offline help identifies overrides without printing endpoint URLs.
func TestDeploymentHelpTarget(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PATH", t.TempDir())
	if err := os.Mkdir("deploy", 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"forj.deploy.yml", "deploy/production.yml"} {
		if err := os.WriteFile(path, []byte(deploymentFixture), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const endpoint = "unix:///tmp/private.sock"
	for _, tc := range []struct{ host, context, want string }{
		{"", "", "active Docker context"},
		{"", "lab-east", `Docker context "lab-east"`},
		{endpoint, "", "host selected by DOCKER_HOST"},
		{"", endpoint, "context selected by DOCKER_CONTEXT"},
		{endpoint, "lab-east", "both DOCKER_HOST and DOCKER_CONTEXT"},
	} {
		t.Setenv("DOCKER_HOST", tc.host)
		t.Setenv("DOCKER_CONTEXT", tc.context)
		for _, args := range [][]string{{"--help"}, {"--env=production", "up", "--help"}} {
			var out strings.Builder
			cmd, handled, err := deploymentCommand(args, &out)
			if err != nil || cmd != nil || !handled || !strings.Contains(out.String(), tc.want) || strings.Contains(out.String(), endpoint) {
				t.Errorf("%v expected %q, got %q (%v)", args, tc.want, out.String(), err)
			}
		}
	}
}

// TestDeploymentHelpSelection protects source help and gives recovery steps when a binding is missing.
func TestDeploymentHelpSelection(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, args := range [][]string{nil, {"--help"}, {"about"}, {"--version"}, {"completion"}} {
		if cmd, handled, err := deploymentCommand(args, io.Discard); cmd != nil || handled || err != nil {
			t.Errorf("captured unbound %v: %v", args, err)
		}
	}
	for name, hint := range map[string]string{"production": "forj deploy --dry-run", "staging": "environment name"} {
		if _, handled, err := deploymentCommand([]string{"--env", name, "about"}, io.Discard); !handled || err == nil || !strings.Contains(err.Error(), hint) {
			t.Errorf("missing %s: %v", name, err)
		}
	}
	if err := os.WriteFile("forj.deploy.yml", []byte(deploymentFixture), 0600); err != nil {
		t.Fatal(err)
	}
	if _, handled, err := deploymentCommand([]string{"deploy", "--dry-run"}, io.Discard); !handled || err == nil || !strings.Contains(err.Error(), "Project root") {
		t.Errorf("bundle preview: %v", err)
	}
}

// TestDeploymentDatabaseEnvironment checks binding ownership before applying production file precedence.
func TestDeploymentDatabaseEnvironment(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("ADMIN_DB_HOST", "development")
	if err := os.Mkdir("deploy", 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"forj.deploy.yml", "deploy/production.yml"} {
		if err := os.WriteFile(path, []byte(compose.GeneratedHeader+deploymentFixture+"migrations: [migrate_admin]\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := deploymentCommand([]string{"ps"}, io.Discard); !os.IsNotExist(err) {
		t.Fatalf("missing generated Compose file: %v", err)
	}
	if err := os.WriteFile("compose.yml", []byte(compose.GeneratedHeader+"DB_HOST: "+compose.FileValue("ADMIN_DB_HOST")), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("production.env", []byte("ADMIN_DB_HOST=production-db\n"), 0600); err != nil {
		t.Fatal(err)
	}
	check := func(shell bool, args ...string) {
		t.Helper()
		cmd, handled, err := deploymentCommand(args, io.Discard)
		if !handled || cmd == nil || err != nil || slices.Contains(cmd.Env, "ADMIN_DB_HOST=development") != shell {
			t.Fatalf("unexpected database environment for %v, shell=%v: %v", args, shell, err)
		}
		if !shell && !slices.Contains(cmd.Env, "ADMIN_DB_HOST=production-db") {
			t.Fatalf("production database environment missing for %v", args)
		}
	}
	check(false, "ps")
	check(false, "--env", "production", "ps")
	if runtime.GOOS != "windows" {
		bin := t.TempDir()
		t.Setenv("PATH", bin)
		const docker = `#!/bin/sh
case "$1 $2" in
"volume create") echo "${4#*=}" >owner ;;
"volume inspect") read -r owner <owner; echo "$owner" ;;
"volume rm") /bin/rm owner ;;
"ps -aq"|"ps -a") ;;
"compose --project-name") test -f owner && test "${ADMIN_DB_HOST:-}" = production-db && : >started ;;
*) exit 1 ;;
esac`
		if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(docker), 0700); err != nil {
			t.Fatal(err)
		}
		if cmd, handled, err := deploymentCommand([]string{"--env", "production", "up"}, io.Discard); !handled || cmd != nil || err != nil {
			t.Fatalf("start with private database settings: %v", err)
		}
		if _, err := os.Stat("started"); err != nil {
			t.Fatal("Compose did not start with private database settings under the host lock")
		}
	}
	if err := os.WriteFile("forj.deploy.yml", []byte(deploymentFixture+"migrations: [migrate_admin]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	check(true, "up")
}

// TestDeploymentSavedStart keeps relative paths, overrides and production database values on a managed restart.
func TestDeploymentSavedStart(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("ADMIN_DB_HOST", "development")
	t.Setenv("PRIVATE_NETWORK", "retain")
	binding, err := compose.ParseBinding([]byte(deploymentFixture))
	if err != nil {
		t.Fatal(err)
	}
	binding.Domain = "shop.example.com"
	binding.EnvFile = "deploy/production/.env"
	binding.Files = []string{"deploy/production/compose.yaml", "deploy/production/compose.override.yaml"}
	binding.Migrations = []string{"migrate_admin"}
	if err := os.MkdirAll(filepath.Dir(binding.EnvFile), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binding.EnvFile, []byte("ADMIN_DB_HOST=production-db\n"), 0600); err != nil {
		t.Fatal(err)
	}
	const prefix = "forj --env production"
	manifest := compose.GeneratedHeader + "DB_HOST: " + compose.FileValue("ADMIN_DB_HOST")
	d := composeDeployment{Binding: binding, generated: true, savedManifest: manifest}
	cmd, err := d.command([]string{"up", "--wait-timeout", "30"}, prefix)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"compose", "--project-name", binding.Project, "--env-file", binding.EnvFile, "--project-directory", filepath.Dir(binding.Files[0]),
		"--file", "-", "--file", binding.Files[1], "up", "--detach", "--wait", "--wait-timeout", "30"}
	if !slices.Equal(cmd.Args[1:], want) || cmd.Stdin == nil {
		t.Fatalf("unexpected start command: %v", cmd.Args)
	}
	data, err := io.ReadAll(cmd.Stdin)
	if err != nil || string(data) != manifest || !slices.Contains(cmd.Env, "ADMIN_DB_HOST=production-db") || !slices.Contains(cmd.Env, "PRIVATE_NETWORK=retain") {
		t.Fatalf("saved Compose inputs changed: %v", err)
	}
	if _, err := d.command([]string{"up", "--unsupported"}, prefix); err == nil {
		t.Fatal("accepted unsupported options for a saved deployment")
	}
	for _, operation := range []string{"", "up", "deploy", "ps"} {
		var out strings.Builder
		if err := d.help(&out, prefix, operation); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out.String(), "uses the saved release") != (operation != "ps") {
			t.Fatal(out.String())
		}
	}
}

// TestDeploymentContextChecks verifies that switching daemons cannot redirect App or Compose commands.
func TestDeploymentContextChecks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("PATH", root)
	for _, path := range []string{"deploy", "_data/forj"} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, path), []byte(data), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write("docker", `#!/bin/sh
echo "$*" >> calls
case "$*" in
  "info --format {{.ID}}"|"--host ssh://ops@host info --format {{.ID}}") echo "$DAEMON" ;;
  *) exit 1 ;;
esac
`)
	const history = "_data/forj/production-releases.json"
	const binding = "deploy/production.yml"
	write(history, `{"Active":{"Project":"shop-prod","Daemon":"saved"}}`)
	write(binding, compose.GeneratedHeader+deploymentFixture)
	t.Setenv("DAEMON", "other")
	for _, action := range []string{"down", "about", "up", "logs", "ps", "deploy", "restart", "start", "stop"} {
		cmd, handled, err := deploymentCommand([]string{"--env=production", action}, io.Discard)
		if !handled || cmd != nil || err == nil || !strings.Contains(err.Error(), "docker context show") {
			t.Errorf("%s expected context check, got %v %v", action, cmd, err)
		}
	}
	write(binding, compose.GeneratedHeader+deploymentFixture+"host: ops@host\n")
	if _, _, err := deploymentCommand([]string{"--env=production", "ps"}, io.Discard); err == nil || !strings.Contains(err.Error(), "ops@host") {
		t.Fatalf("missing SSH guidance: %v", err)
	}
	t.Setenv("DAEMON", "saved")
	if cmd, _, err := deploymentCommand([]string{"--env=production", "ps"}, io.Discard); err != nil || cmd == nil {
		t.Fatalf("matching target: %v", err)
	}
	write(history, "{")
	if _, _, err := deploymentCommand([]string{"--env=production", "ps"}, io.Discard); err == nil || !strings.Contains(err.Error(), history) {
		t.Fatalf("corrupt history: %v", err)
	}
	write("calls", "")
	write(binding, deploymentFixture)
	write("forj.deploy.yml", compose.GeneratedHeader+deploymentFixture)
	for _, args := range [][]string{{"--env=production", "ps"}, {"up"}} {
		if cmd, _, err := deploymentCommand(args, io.Discard); cmd == nil || err != nil {
			t.Errorf("unexpected history dependency for %v: %v", args, err)
		}
	}
	if b, err := os.ReadFile("calls"); err != nil || len(b) != 0 {
		t.Fatalf("unexpected Docker probes: %s %v", b, err)
	}
}

// TestDeploymentCompletions uses the saved binding without trusting arbitrary names or invoking Docker.
func TestDeploymentCompletions(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PATH", t.TempDir())
	if err := os.MkdirAll("deploy/folder.yml", 0700); err != nil {
		t.Fatal(err)
	}
	fixture := deploymentFixture + "migrations: [migrate_app, 'unsafe name']\n"
	for _, name := range []string{"production.yml", "preview.yml", "example.yaml", "not valid.yml"} {
		if err := os.WriteFile(filepath.Join("deploy", name), []byte(fixture), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		words []string
		want  []string
	}{
		{[]string{"--env", "pr"}, []string{"preview", "production"}},
		{[]string{"--env=prod"}, []string{"--env=production"}},
		{[]string{"--env", ""}, []string{"preview", "production"}},
		{[]string{"--env=production", "a"}, []string{"about", "admin", "app"}},
		{[]string{"--env=production", "--", ""}, []string{"admin", "app"}},
		{[]string{"--env=production", "--", "admin", ""}, []string{"--help", "about"}},
		{[]string{"--env=production", "--", "unknown", ""}, nil},
		{[]string{"--env=production", "--", "admin", "about", ""}, nil},
		{[]string{"--env=production", "d"}, []string{"deploy", "down"}},
		{[]string{"--env", "production", "help", "s"}, []string{"start", "stop"}},
		{[]string{"--env=production", "logs", ""}, []string{"--follow", "--help", "--since", "--tail", "-f", "api", "migrate_app", "staff"}},
		{[]string{"--env=production", "up", "--w"}, []string{"--wait-timeout"}},
		{[]string{"--env=production", "ps", "--"}, []string{"--all", "--format", "--help", "--quiet"}},
		{[]string{"--env=production", "stop", "s"}, []string{"staff"}},
		{[]string{"--env=production", "admin", "a"}, []string{"about"}},
		{[]string{"--env=production", "deploy", "--"}, []string{"--help"}},
		{[]string{"--env=production", "admin", "run", ""}, nil},
		{[]string{"--env=production", "unknown", ""}, nil},
		{[]string{"--env=missing", ""}, nil},
	} {
		if got := completions(nil, tc.words, false); !slices.Equal(got, tc.want) {
			t.Errorf("%q: got %q want %q", tc.words, got, tc.want)
		}
	}
	for _, data := range []string{fixture, "not: a binding"} {
		if err := os.WriteFile("forj.deploy.yml", []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		want := []string{"logs"}
		if data != fixture {
			want = nil
		}
		if got := completions(nil, []string{"l"}, false); !slices.Equal(got, want) {
			t.Errorf("portable completion returned %v", got)
		}
	}
	if _, _, err := deploymentCommand([]string{"--env", "other", "about"}, io.Discard); err == nil || !strings.Contains(err.Error(), "without --env") {
		t.Fatalf("expected bundle-specific help: %v", err)
	}
}
