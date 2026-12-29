package deploy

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
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{nil, []string{"ops@host", "shop-prod", "forj about", "forj app --help", "forj admin --help", "forj logs -f", "forj deploy to run migrations"}},
		{[]string{"--help"}, []string{"ops@host", "forj COMMAND", "ps", "down"}},
		{[]string{"use", "production", "--help"}, []string{"forj use production about", "forj use production admin --help"}},
		{[]string{"use", "production", "-h"}, []string{"forj use production logs -f", "Run forj deploy from the Project root", "forj deploy:status"}},
		{[]string{"use", "production", "up", "--help"}, []string{"After a portable render", "uses the saved release"}},
		{[]string{"use", "production", "deploy", "--help"}, []string{"Run forj deploy from the Project root", "ship source changes"}},
		{[]string{"help", "ps"}, []string{"forj ps [--all]", "--format json"}},
		{[]string{"use", "production", "logs", "--help"}, []string{"forj use production logs", "--tail", "--since"}},
		{[]string{"use", "production", "down", "--help"}, []string{"keep named volumes", "without confirmation", "open a console with forj use production"}},
		{[]string{"deploy", "-h"}, []string{"forj deploy to run migrations"}},
		{[]string{"up", "--help"}, []string{"--wait-timeout", "forj deploy to run migrations"}},
	} {
		var out strings.Builder
		cmd, handled, err := Dispatch(tc.args, &out)
		if err != nil || cmd != nil || !handled {
			t.Fatalf("%v: handled=%v command=%v error=%v", tc.args, handled, cmd, err)
		}
		for _, want := range tc.want {
			if !strings.Contains(out.String(), want) {
				t.Errorf("%v missing %q in %s", tc.args, want, out.String())
			}
		}
		if len(tc.args) == 3 && tc.args[2] == "-h" && (strings.Contains(out.String(), "  deploy ") || strings.Contains(out.String(), "portable render")) {
			t.Fatalf("scoped help mixes the saved bundle with source deployment: %s", out.String())
		}
	}
	if err := os.WriteFile("compose.yml", []byte(compose.GeneratedHeader+"services: {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"app", "--help"}, {"admin", "--help"}, {"about", "--help"}} {
		if _, handled, err := Dispatch(args, io.Discard); !handled || err == nil || !strings.Contains(err.Error(), "list ") {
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
	for _, name := range []string{"production", "qa-eu"} {
		if err := os.WriteFile("deploy/"+name+".yml", []byte(deploymentFixture), 0600); err != nil {
			t.Fatal(err)
		}
		for _, op := range []string{"deploy:status", "deploy:rollback", "deploy:unroute"} {
			if got := Hint([]string{"use", name, op}, true); got != "Run forj use "+name+" ps to inspect this Compose project." {
				t.Fatalf("hint for %s on %s left the selected target: %s", op, name, got)
			}
		}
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
		{"deploy logs", false, "Run forj use production logs -f"},
		{"use production status", true, "Run forj use production ps to inspect services."},
		{"use qa-eu status", true, "Run forj use qa-eu ps to inspect services."},
		{"status", true, "Run forj ps to inspect services."},
		{"status", false, ""},
		{"deploy:log", false, "Run forj use production logs -f"},
		{"deploy:logs", true, "Run forj logs -f"},
		{"use staging deploy:logs", true, "Run forj use staging logs -f"},
		{"use production deploy:status", true, "Run forj deploy:status from the Project root."},
		{"use production deploy:rollback", true, "Run forj deploy:rollback from the Project root in the checkout that deployed this release."},
		{"deploy:unroute", true, "Run forj deploy:unroute from the Project root in the checkout that deployed this release."},
		{"deploy:ci", true, "Run forj deploy:ci --help from the Project root."},
		{"use production deploy:listen", true, "Run forj deploy:listen --help from the Project root."},
		{"deploy:status", true, "Run forj ps here. Release history lives in the deploying checkout."},
		{"use production migrate:status", true, "Preview pending migrations with forj use production migrate --dry-run"},
		{"use production admin custom", true, ""},
		{"deploy --host", false, ""},
		{"deploy:status", false, ""},
	} {
		if got := Hint(strings.Fields(tc.args), tc.bound); got != tc.want {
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
		for _, args := range [][]string{{"--help"}, {"use", "production", "up", "--help"}} {
			var out strings.Builder
			cmd, handled, err := Dispatch(args, &out)
			if err != nil || cmd != nil || !handled || !strings.Contains(out.String(), tc.want) || strings.Contains(out.String(), endpoint) {
				t.Errorf("%v expected %q, got %q (%v)", args, tc.want, out.String(), err)
			}
		}
	}
}

// TestConsoleHelp leads with commands that work at the current prompt.
func TestConsoleHelp(t *testing.T) {
	d := selectedDeployment{saved: true}
	for operation, first := range map[string]string{
		"":       "Commands\n",
		"up":     "up [SERVICE...]",
		"deploy": "up uses the saved release.",
		"logs":   "logs [SERVICE...]",
	} {
		var out strings.Builder
		if err := d.help(&out, operation); err != nil {
			t.Fatal(err)
		}
		got := out.String()
		if !strings.HasPrefix(got, first) || strings.Contains(got, "portable render") ||
			strings.Contains(got, "type exit and run forj deploy") != (operation != "logs") ||
			strings.Contains(got, "the saved release") != (operation != "logs") {
			t.Errorf("console help for %q: %s", operation, got)
		}
	}
}

// TestDeploymentHelpSelection protects source help and gives recovery steps when a binding is missing.
func TestDeploymentHelpSelection(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, args := range [][]string{nil, {"--help"}, {"about"}, {"--version"}, {"completion"}} {
		if cmd, handled, err := Dispatch(args, io.Discard); cmd != nil || handled || err != nil {
			t.Errorf("captured unbound %v: %v", args, err)
		}
	}
	for name, hint := range map[string]string{"production": "forj deploy --dry-run", "staging": "forj use to list targets"} {
		if _, handled, err := Dispatch([]string{"use", name, "about"}, io.Discard); !handled || err == nil || !strings.Contains(err.Error(), hint) {
			t.Errorf("missing %s: %v", name, err)
		}
	}
	if err := os.Mkdir("deploy", 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"qa", "production"} {
		if err := os.WriteFile("deploy/"+name+".yml", []byte(deploymentFixture), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cmd, handled, err := Dispatch([]string{"use", "prod", "down"}, io.Discard)
	if cmd != nil || !handled || err == nil || !strings.Contains(err.Error(), "deploy/prod.yml") ||
		!strings.Contains(err.Error(), "production, qa") || strings.Contains(err.Error(), "down") {
		t.Fatalf("misspelled target must list names without suggesting a destructive retry: %v", err)
	}
	if err := os.WriteFile("forj.deploy.yml", []byte(deploymentFixture), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Dispatch([]string{"use", "other", "about"}, io.Discard); err == nil || !strings.Contains(err.Error(), "Run forj --help in this bundle") {
		t.Fatalf("expected bundle-specific help: %v", err)
	}
	if _, handled, err := Dispatch([]string{"deploy", "--dry-run"}, io.Discard); !handled || err == nil || !strings.Contains(err.Error(), "Project root") {
		t.Errorf("bundle preview: %v", err)
	}
}

// TestDeploymentCompletionAppHelp keeps collision recovery executable without Docker.
func TestDeploymentCompletionAppHelp(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PATH", t.TempDir())
	if err := os.Mkdir("deploy", 0700); err != nil {
		t.Fatal(err)
	}
	fixture := deploymentFixture + `  completion: {service: complete, binary: /completion}
  logs: {service: app-logs, binary: /logs}
  help: {service: app-help, binary: /help}
  use: {service: app-use, binary: /use}
`
	for _, path := range []string{"forj.deploy.yml", "deploy/production.yml"} {
		if err := os.WriteFile(path, []byte(fixture), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, selection := range [][]string{nil, {"use", "production"}} {
		prefix := "forj"
		if len(selection) > 0 {
			prefix += " use production"
		}
		var out strings.Builder
		args := append(append([]string{}, selection...), "--help")
		if cmd, handled, err := Dispatch(args, &out); cmd != nil || !handled || err != nil {
			t.Fatalf("offline help: %v, %v, %v", cmd, handled, err)
		}
		names, handled := Completions(selection)
		if !handled || !slices.Contains(names, "--") {
			t.Errorf("missing App escape for %v: %v", selection, names)
		}
		for _, name := range []string{"completion", "use"} {
			want := prefix + " " + name + " --help"
			if len(selection) == 0 {
				want = "forj -- " + name + " --help"
			}
			if !strings.Contains(out.String(), want) {
				t.Fatalf("missing %s in %s", want, out.String())
			}
			if slices.Contains(names, name) != (len(selection) > 0) {
				t.Errorf("unexpected %s completion for %v: %v", name, selection, names)
			}
		}
		if !strings.Contains(out.String(), prefix+" -- logs --help") || !strings.Contains(out.String(), prefix+" -- help --help") {
			t.Fatalf("unusable App help examples: %s", out.String())
		}
		helpArgs := append(slices.Clone(selection), "help")
		names, handled = Completions(helpArgs)
		if !handled || !slices.Contains(names, "admin") || slices.Contains(names, "help") || slices.Contains(names, "--") {
			t.Errorf("App help suggestions for %v: %v", selection, names)
		}
		for _, tc := range []struct{ args, want []string }{
			{[]string{"--"}, []string{"admin", "app", "completion", "help", "logs", "use"}},
			{[]string{"--", "use"}, []string{"--help", "about"}},
			{[]string{"--", "completion"}, []string{"--help", "about"}},
		} {
			names, handled := Completions(append(append([]string{}, selection...), tc.args...))
			if !handled || !slices.Equal(names, tc.want) {
				t.Errorf("escaped App suggestions for %v: %v", selection, names)
			}
		}
		if len(selection) > 0 {
			names, handled := Completions(append(append([]string{}, selection...), "completion"))
			if !handled || !slices.Equal(names, []string{"--help", "about"}) {
				t.Errorf("explicit completion App suggestions: %v", names)
			}
		}
		for _, spelling := range [][]string{{"help", "logs"}, {"logs", "--help"}} {
			out.Reset()
			cmd, handled, err := Dispatch(append(append([]string{}, selection...), spelling...), &out)
			if cmd != nil || !handled || err != nil || !strings.Contains(out.String(), "Read or follow service logs") {
				t.Fatalf("operation help precedence: %v, %v, %v", cmd, handled, err)
			}
		}
	}
	if _, _, err := Dispatch([]string{"--", "completion"}, io.Discard); err == nil || !strings.Contains(err.Error(), "Try forj -- completion --help") {
		t.Fatalf("completion App recovery: %v", err)
	}
	if _, _, err := Dispatch([]string{"use", "production", "completion"}, io.Discard); err == nil || !strings.Contains(err.Error(), "Try forj use production completion --help") {
		t.Fatalf("explicit completion App recovery: %v", err)
	}
}

// TestDeploymentDatabaseEnvironment checks binding ownership before applying production file precedence.
func TestDeploymentDatabaseEnvironment(t *testing.T) {
	t.Setenv("DOCKER_CONTEXT", "fixture")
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
	if _, _, err := Dispatch([]string{"ps"}, io.Discard); !os.IsNotExist(err) {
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
		cmd, handled, err := Dispatch(args, io.Discard)
		if !handled || cmd == nil || err != nil || slices.Contains(cmd.Env, "ADMIN_DB_HOST=development") != shell {
			t.Fatalf("unexpected database environment for %v, shell=%v: %v", args, shell, err)
		}
		if !shell && !slices.Contains(cmd.Env, "ADMIN_DB_HOST=production-db") {
			t.Fatalf("production database environment missing for %v", args)
		}
	}
	check(false, "ps")
	check(false, "use", "production", "ps")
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
		if cmd, handled, err := Dispatch([]string{"use", "production", "up"}, io.Discard); !handled || cmd != nil || err != nil {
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
	const prefix = "forj use production"
	manifest := compose.GeneratedHeader + "DB_HOST: " + compose.FileValue("ADMIN_DB_HOST")
	d := composeDeployment{Binding: binding, generated: true, savedManifest: manifest}
	cmd, err := d.command(t.Context(), []string{"up", "--wait-timeout", "30"})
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
	if err := (selectedDeployment{composeDeployment: d}).validateOperation([]string{"up", "--unsupported"}); err == nil {
		t.Fatal("accepted unsupported options for a saved deployment")
	}
	selection := selectedDeployment{composeDeployment: d, prefix: prefix, saved: true}
	for _, operation := range []string{"", "up", "deploy", "ps"} {
		var out strings.Builder
		if err := selection.help(&out, operation); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out.String(), "the saved release") != (operation != "ps") {
			t.Fatal(out.String())
		}
	}
}

// TestDeploymentContextChecks verifies that switching daemons cannot redirect App or Compose commands.
func TestDeploymentContextChecks(t *testing.T) {
	t.Setenv("DOCKER_CONTEXT", "fixture")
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
	for _, action := range []string{"down", "about", "up", "logs", "ps", "restart", "start", "stop"} {
		cmd, handled, err := Dispatch([]string{"use", "production", action}, io.Discard)
		if !handled || cmd != nil || err == nil || !strings.Contains(err.Error(), "docker context show") {
			t.Errorf("%s expected context check, got %v %v", action, cmd, err)
		}
	}
	write(binding, compose.GeneratedHeader+deploymentFixture+"host: ops@host\n")
	if _, _, err := Dispatch([]string{"use", "production", "ps"}, io.Discard); err == nil || !strings.Contains(err.Error(), "ops@host") {
		t.Fatalf("missing SSH guidance: %v", err)
	}
	t.Setenv("DAEMON", "saved")
	if cmd, _, err := Dispatch([]string{"use", "production", "ps"}, io.Discard); err != nil || cmd == nil {
		t.Fatalf("matching target: %v", err)
	}
	write(history, "{")
	if _, _, err := Dispatch([]string{"use", "production", "ps"}, io.Discard); err == nil || !strings.Contains(err.Error(), history) {
		t.Fatalf("corrupt history: %v", err)
	}
	write("calls", "")
	write(binding, deploymentFixture)
	write("forj.deploy.yml", compose.GeneratedHeader+deploymentFixture)
	for _, args := range [][]string{{"use", "production", "ps"}, {"up"}} {
		if cmd, _, err := Dispatch(args, io.Discard); cmd == nil || err != nil {
			t.Errorf("unexpected history dependency for %v: %v", args, err)
		}
	}
	if b, err := os.ReadFile("calls"); err != nil || len(b) != 0 {
		t.Fatalf("unexpected Docker probes: %s %v", b, err)
	}
}

// TestDeploymentOperationCompletions keeps shell suggestions useful after flags and service filters.
func TestDeploymentOperationCompletions(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PATH", t.TempDir())
	if err := os.Mkdir("deploy", 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"forj.deploy.yml", "deploy/production.yml"} {
		if err := os.WriteFile(path, []byte(deploymentFixture+"migrations: [migrate_app]\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, selection := range [][]string{nil, {"use", "production"}} {
		for _, tc := range []struct {
			args string
			want []string
		}{
			{"logs -f", []string{"--help", "--since", "--tail", "api", "migrate_app", "staff"}},
			{"logs --follow", []string{"--help", "--since", "--tail", "api", "migrate_app", "staff"}},
			{"logs -f staff", []string{"--help", "--since", "--tail", "api", "migrate_app"}},
			{"logs --tail 10 --since=1h api migrate_app", []string{"--follow", "--help", "-f", "staff"}},
			{"logs --since staff", []string{"--follow", "--help", "--tail", "-f", "api", "migrate_app", "staff"}},
			{"logs --tail=10 -f", []string{"--help", "--since", "api", "migrate_app", "staff"}},
			{"up --scale staff=2 --pull=always --wait-timeout 30 api", []string{"--build", "--help", "staff"}},
			{"up --build", []string{"--help", "--pull", "--scale", "--wait-timeout", "api", "staff"}},
			{"ps --format json -q", []string{"--all", "--help", "-a", "api", "staff"}},
			{"ps --all --quiet", []string{"--format", "--help", "api", "staff"}},
			{"restart staff", []string{"--help", "api"}},
			{"start staff api", []string{"--help"}},
			{"stop api", []string{"--help", "staff"}},
			{"logs --tail", nil},
			{"logs --since", nil},
			{"logs --since=", nil},
			{"up --scale", nil},
			{"up --pull", nil},
			{"up --wait-timeout", nil},
			{"ps --format", nil},
			{"logs --tail --follow", nil},
			{"logs --invalid", nil},
			{"logs --build", nil},
			{"logs --help", nil},
			{"stop --follow", nil},
			{"unknown -f", nil},
			{"admin about", nil},
		} {
			args := append(slices.Clone(selection), strings.Fields(tc.args)...)
			got, handled := Completions(args)
			slices.Sort(got)
			if !handled || !slices.Equal(got, tc.want) {
				t.Errorf("%v: got %v, handled %v, want %v", args, got, handled, tc.want)
			}
		}
	}
}
