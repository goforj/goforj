package deploy

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"goforj.dev/internal/compose"
	"goforj.dev/internal/deploy/targets"
)

// TestEscapedAppExamples verifies that advertised selectors, recovery tips and App examples execute.
func TestEscapedAppExamples(t *testing.T) {
	for _, mode := range []string{"portable", "custom", "persisted-custom", "managed", "persisted-managed"} {
		t.Run(mode, func(t *testing.T) {
			selection := setupEscapedAppTarget(t, mode)
			prefix := "forj"
			if len(selection) > 0 {
				prefix += " " + strings.Join(selection, " ")
			}
			for _, name := range []string{"build", "logs", "run", "new", "render"} {
				wantPrefix := prefix + " -- " + name
				if mode == "portable" || mode == "custom" {
					var out bytes.Buffer
					if cmd, handled, err := Dispatch(append(slices.Clone(selection), "--help"), &out); cmd != nil || !handled || err != nil || !strings.Contains(out.String(), wantPrefix+" --help") {
						t.Fatalf("root help omits executable App selector %s: %q, %v", name, out.String(), err)
					}
				}
				args := append(slices.Clone(selection), "--", name)
				if cmd, handled, err := Dispatch(args, io.Discard); cmd != nil || !handled || err == nil || !strings.Contains(err.Error(), "Try "+wantPrefix+" --help") {
					t.Fatalf("%q recovery: cmd=%v, handled=%v, error=%v", args, cmd, handled, err)
				}
				var out bytes.Buffer
				cmd, handled, err := Dispatch(append(args, "about", "--help"), &out)
				if !handled || err != nil {
					t.Fatalf("App command help: handled=%v, error=%v", handled, err)
				}
				if cmd != nil {
					cmd.Stdout = &out
					if err := cmd.Run(); err != nil {
						t.Fatal(err)
					}
				}
				if !strings.Contains(out.String(), "FORJ_COMMAND_PREFIX="+wantPrefix+" ") || !strings.Contains(out.String(), "/"+name+" about --help") {
					t.Fatalf("App examples lost executable selector: %q", out.String())
				}
			}
		})
	}
}

// TestAppStackRemovalScope keeps help, completion and execution on the same
// side of the boundary between an App command and removing the whole stack.
func TestAppStackRemovalScope(t *testing.T) {
	for _, mode := range []string{"custom", "persisted-custom", "managed", "persisted-managed"} {
		t.Run(mode, func(t *testing.T) {
			selection := setupEscapedAppTarget(t, mode)
			for _, line := range []string{"admin down", "admin down --help", "help admin down", "admin help down"} {
				args := append(slices.Clone(selection), strings.Fields(line)...)
				cmd, handled, err := Dispatch(args, io.Discard)
				if cmd != nil || !handled || err == nil || !strings.Contains(err.Error(), "stop SERVICE") || !strings.Contains(err.Error(), "forj use production -- admin down") {
					t.Fatalf("ambiguous %v: %v, %v, %v", args, cmd, handled, err)
				}
			}
			names, handled := Completions(append(slices.Clone(selection), "admin"))
			if handled && slices.Contains(names, "down") {
				t.Fatalf("App offered stack removal: %v", names)
			}
			cmd, handled, err := Dispatch(strings.Fields("use production -- admin down --help"), io.Discard)
			if err == nil || !handled || cmd != nil || !strings.Contains(err.Error(), `can change data in "admin"`) {
				t.Fatalf("explicit App command: %v, %v, %v", cmd, handled, err)
			}
		})
	}
}

// TestEscapedAppCompletions keeps source collisions behind an executable selector in every binding.
func TestEscapedAppCompletions(t *testing.T) {
	for _, mode := range []string{"portable", "custom", "persisted-custom", "managed", "persisted-managed"} {
		t.Run(mode, func(t *testing.T) {
			selection := setupEscapedAppTarget(t, mode)
			if !strings.HasPrefix(mode, "persisted") {
				names, handled := Completions(selection)
				if !handled || !slices.Contains(names, "--") {
					t.Fatalf("missing App escape: %v, %v", names, handled)
				}
				for _, name := range []string{"build", "new", "run", "render"} {
					if slices.Contains(names, name) {
						t.Errorf("unescaped source collision %s: %v", name, names)
					}
				}
			}
			names, handled := Completions(append(slices.Clone(selection), "--"))
			if !handled || !slices.Contains(names, "build") || !slices.Contains(names, "logs") {
				t.Fatalf("escaped App names: %v, %v", names, handled)
			}
			for _, name := range []string{"build", "logs", "run", "new", "render"} {
				names, handled := Completions(append(slices.Clone(selection), "--", name))
				if !handled || !slices.Equal(names, []string{"--help", "about"}) {
					t.Errorf("escaped %s help: %v, %v", name, names, handled)
				}
				if name != "logs" {
					names, _ := Completions(append(slices.Clone(selection), name))
					if slices.Contains(names, "--help") || slices.Contains(names, "about") {
						t.Errorf("unescaped %s suggests unreachable App commands: %v", name, names)
					}
				}
			}
		})
	}
}

// setupManagedHelp isolates shared target metadata from Docker and user selections.
func setupManagedHelp(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	t.Setenv("FORJ_CONFIG_DIR", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	t.Setenv("CI", "")
	t.Setenv("DOCKER_HOST", "unix:///private-development.sock")
	t.Setenv("DOCKER_CONTEXT", "development")
	for path, body := range map[string]string{
		".goforj.yml": "project_name: Shop\nmodule_name: example.com/shop\n",
		"deploy.yaml": "targets:\n  qa-eu:\n    context: fixture\n  staging:\n    host: ops@staging\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

// TestManagedTargetHelpOffline uses shared metadata even before any local deployment files exist.
func TestManagedTargetHelpOffline(t *testing.T) {
	setupManagedHelp(t)
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"use", "qa-eu", "--help"}, []string{`Docker context "fixture"`, "shop-qa-eu", "forj use qa-eu COMMAND", "forj use qa-eu APP --help", "forj use qa-eu --no-interaction COMMAND", "forj use qa-eu deploy:status", "forj use qa-eu deploy --dry-run"}},
		{[]string{"use", "staging", "logs", "--help"}, []string{"ops@staging", "forj use staging logs", "--tail", "--since"}},
		{[]string{"use", "qa-eu", "help", "down"}, []string{"forj use qa-eu down", "keep named volumes", "--no-interaction"}},
		{[]string{"use", "qa-eu", "up", "-h"}, []string{"Start the saved release", "can rerun migrations", "forj use qa-eu start SERVICE", "forj deploy --target qa-eu from the Project root"}},
	} {
		var out strings.Builder
		cmd, handled, err := Dispatch(tc.args, &out)
		if cmd != nil || !handled || err != nil {
			t.Fatalf("%v: %v, %v, %v", tc.args, cmd, handled, err)
		}
		for _, want := range tc.want {
			if !strings.Contains(out.String(), want) {
				t.Errorf("%v missing %q: %s", tc.args, want, out.String())
			}
		}
		for _, stale := range []string{"console", "type exit", "portable render", "private-development", "  deploy "} {
			if strings.Contains(out.String(), stale) {
				t.Errorf("obsolete help %q: %s", stale, out.String())
			}
		}
	}
	if err := targets.Select(targets.Selection{Name: "qa-eu", Project: "shop-qa-eu", Context: "fixture", Daemon: "saved"}); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	cmd, handled, err := Dispatch([]string{"logs", "--help"}, &out)
	if cmd != nil || !handled || err != nil || !strings.Contains(out.String(), "forj logs") || !strings.Contains(out.String(), `Docker context "fixture"`) {
		t.Fatalf("selected help: %v, %v, %v, %s", cmd, handled, err, out.String())
	}
}

// TestManagedOperationErrorsOffline keeps syntax errors visible when the
// deployment is unreachable, for both saved selections and one-off commands.
func TestManagedOperationErrorsOffline(t *testing.T) {
	setupManagedHelp(t)
	if err := targets.Select(targets.Selection{Name: "qa-eu", Project: "shop-qa-eu", Context: "fixture", Daemon: "pinned"}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ args, want, help string }{
		{"use staging logs --tail", "--tail requires a value", "forj use staging logs --help"},
		{"use staging --no-interaction down --volumes", `down does not support "--volumes"`, "forj use staging down --help"},
		{"ps --wrong", `ps does not support "--wrong"`, "forj ps --help"},
		{"up --pull=", "--pull requires a value", "forj up --help"},
	} {
		cmd, handled, err := Dispatch(strings.Fields(tc.args), io.Discard)
		if cmd != nil || !handled || err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), tc.help) {
			t.Errorf("%s: %v, %v, %v", tc.args, cmd, handled, err)
		}
	}
}

// TestManagedTargetCompletionsOffline suggests host-independent lifecycle syntax for shared targets.
func TestManagedTargetCompletionsOffline(t *testing.T) {
	setupManagedHelp(t)
	for _, tc := range []struct {
		args []string
		want []string
		omit []string
	}{
		{[]string{"use"}, []string{"qa-eu", "staging", "local", "--help"}, nil},
		{[]string{"use", "qa-eu"}, []string{"ps", "logs", "down", "--no-interaction", "deploy", "deploy:status"}, nil},
		{[]string{"use", "qa-eu", "logs"}, []string{"--tail", "--since", "-f"}, nil},
		{[]string{"--dev", "use", "qa-eu", "logs"}, []string{"--tail", "--since", "-f"}, nil},
		{[]string{"use", "qa-eu", "--x", "logs"}, []string{"--tail", "--since", "-f"}, nil},
		{[]string{"use", "qa-eu", "--no-interaction"}, []string{"restart", "stop", "deploy", "deploy:rollback"}, []string{"--no-interaction"}},
		{[]string{"use", "qa-eu", "ps", "--all"}, []string{"--format", "--quiet"}, []string{"--all", "-a"}},
	} {
		got, handled := Completions(tc.args)
		if !handled {
			t.Fatalf("completion fell through: %v", tc.args)
		}
		for _, want := range tc.want {
			if !slices.Contains(got, want) {
				t.Errorf("%v missing %q: %v", tc.args, want, got)
			}
		}
		for _, omit := range tc.omit {
			if slices.Contains(got, omit) {
				t.Errorf("%v included %q: %v", tc.args, omit, got)
			}
		}
	}
	if err := targets.Select(targets.Selection{Name: "qa-eu", Project: "shop-qa-eu", Context: "fixture", Daemon: "saved"}); err != nil {
		t.Fatal(err)
	}
	got, handled := Completions([]string{"logs"})
	if !handled || !slices.Contains(got, "--tail") {
		t.Fatalf("selected completion: %v, %v", got, handled)
	}
	for _, args := range [][]string{nil, {"build"}, {"make:controller"}} {
		if _, handled := Completions(args); handled {
			t.Errorf("source completion intercepted: %v", args)
		}
	}
	if got, handled := Completions([]string{"use", "missing"}); !handled || len(got) != 0 {
		t.Fatalf("missing target completion: %v, %v", got, handled)
	}
}

// TestManagedAppCompletions uses the checkout as an offline hint, including
// named Apps and commands that need an explicit App selector.
func TestManagedAppCompletions(t *testing.T) {
	setupManagedHelp(t)
	config := "project_name: shop\nrender:\n  components: [cli, web_api]\napps:\n  admin:\n    components: [cli, web_api, database_sqlite]\n  worker:\n    components: [cli]\n  logs:\n    components: [cli, web_api]\n"
	if err := os.WriteFile(".goforj.yml", []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tail := range [][]string{nil, {"--no-interaction"}, {"help"}, {"--"}} {
		names, handled := Completions(append([]string{"use", "staging"}, tail...))
		if !handled || !slices.Contains(names, "app") || !slices.Contains(names, "admin") || slices.Contains(names, "worker") {
			t.Fatalf("offline App suggestions after %v: %v", tail, names)
		}
		if len(tail) == 0 && (!slices.Contains(names, "about") || !slices.Contains(names, "--")) {
			t.Fatalf("missing default App command or selector: %v", names)
		}
	}
	for _, op := range []string{"logs", "ps", "up", "start", "stop", "restart", "down"} {
		names, handled := Completions([]string{"use", "staging", op})
		if !handled || slices.Contains(names, "admin") != (op != "down") || slices.Contains(names, "app") != (op != "down") || slices.Contains(names, "worker") {
			t.Errorf("unexpected service hints for %s: %v", op, names)
		}
		if slices.Contains(names, "migrate_admin") != (op == "logs") {
			t.Errorf("migration suggestion for %s: %v", op, names)
		}
	}
	got, handled := Completions([]string{"use", "staging", "logs", "--tail", "10", "admin"})
	if !handled || !slices.Contains(got, "app") || slices.Contains(got, "admin") || slices.Contains(got, "--tail") {
		t.Fatalf("selected services and flags repeated: %v", got)
	}
	for _, tail := range [][]string{{"admin"}, {"--", "logs"}} {
		got, handled := Completions(append([]string{"use", "staging"}, tail...))
		if !handled || !slices.Equal(got, []string{"--help", "about"}) {
			t.Fatalf("App command suggestions after %v: %v", tail, got)
		}
	}
	if err := os.Remove(".goforj.yml"); err != nil {
		t.Fatal(err)
	}
	got, handled = Completions([]string{"use", "staging"})
	if !handled || !slices.Contains(got, "ps") || slices.Contains(got, "admin") {
		t.Fatalf("lifecycle help depends on local App files: %v", got)
	}
}

// TestDeploymentHints preserves the selected name and never invents a production target.
func TestDeploymentHints(t *testing.T) {
	setupManagedHelp(t)
	for _, tc := range []struct {
		args  string
		bound bool
		want  string
	}{
		{"", false, ""},
		{"deploy status", false, "Run forj deploy:status"},
		{"deploy logs", false, "Choose a target with forj use NAME, then run forj logs -f. Run forj use to list targets."},
		{"deploy:log", false, "Choose a target with forj use NAME, then run forj logs -f. Run forj use to list targets."},
		{"use qa-eu status", true, "Run forj use qa-eu ps to inspect services."},
		{"--dev use qa-eu status", true, "Run forj use qa-eu ps to inspect services."},
		{"use staging -x --no-interaction status", true, "Run forj use staging ps to inspect services."},
		{"use staging -- app --dev status", true, ""},
		{"use qa-eu deploy:status", true, "Run forj deploy:status --target qa-eu from the Project root."},
		{"use staging deploy:rollback", true, "Run forj deploy:rollback --target staging from the Project root."},
		{"use staging deploy:unroute", true, "Run forj deploy:unroute --target staging from the Project root."},
		{"use staging --no-interaction deploy:rollback", true, "Run forj deploy:rollback --target staging --no-interaction from the Project root."},
		{"use staging --no-interaction deploy:unroute", true, "Run forj deploy:unroute --target staging --no-interaction from the Project root."},
		{"use staging --no-interaction deploy:status", true, "Run forj deploy:status --target staging from the Project root."},
		{"use custom deploy:status", true, "Run forj use custom ps to inspect this Compose project."},
		{"use qa-eu deploy:logs", true, "Run forj use qa-eu logs -f"},
		{"use qa-eu migrate:status", true, "Preview pending migrations with forj use qa-eu migrate --dry-run"},
		{"deploy:ci", true, "Run forj deploy:ci --help from the Project root."},
		{"use qa-eu admin custom", true, ""},
	} {
		if got := Hint(strings.Fields(tc.args), tc.bound); got != tc.want {
			t.Errorf("%s: %q; want %q", tc.args, got, tc.want)
		}
	}
	if err := targets.Select(targets.Selection{Name: "qa-eu", Project: "shop-qa-eu", Context: "fixture", Daemon: "saved"}); err != nil {
		t.Fatal(err)
	}
	if got := Hint([]string{"deploy:logs"}, false); got != "Run forj logs -f" {
		t.Fatal(got)
	}
	if got := Hint([]string{"deploy:status"}, true); !strings.Contains(got, "--target qa-eu") {
		t.Fatal(got)
	}
}

// TestPortableHelpOffline keeps bundle-specific guidance independent of any Project target.
func TestPortableHelpOffline(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("FORJ_CONFIG_DIR", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	if err := os.WriteFile("forj.deploy.yml", []byte(compose.GeneratedHeader+strings.Replace(deploymentFixture, "[compose.yml, production.yml]", "[compose.yaml]", 1)+"migrations: [migrate_app]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{nil, {"--help"}, {"help", "up"}, {"deploy", "--help"}} {
		var out strings.Builder
		cmd, handled, err := Dispatch(args, &out)
		if cmd != nil || !handled || err != nil || !strings.Contains(out.String(), "forj deploy here") || !strings.Contains(out.String(), "forj deploy to run migrations") {
			t.Fatalf("portable help %v: %v, %v, %v, %s", args, cmd, handled, err, out.String())
		}
		if strings.Contains(out.String(), "forj start SERVICE") != slices.Contains(args, "up") {
			t.Fatalf("unexpected migration advice for %v: %s", args, out.String())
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
	if err != nil || string(data) != manifest || !slices.Contains(cmd.Env, "ADMIN_DB_HOST=production-db") || slices.Contains(cmd.Env, "PRIVATE_NETWORK=retain") {
		t.Fatalf("saved Compose inputs changed: %v", err)
	}
	if err := (selectedDeployment{composeDeployment: d}).validateOperation([]string{"up", "--unsupported"}); err == nil {
		t.Fatal("accepted unsupported options for a saved deployment")
	}
	selection := selectedDeployment{composeDeployment: d, prefix: prefix, mode: managedDeployment}
	for _, operation := range []string{"", "up", "deploy", "ps"} {
		var out strings.Builder
		if err := selection.help(&out, operation, targetLabel(d.Host)); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out.String(), "the saved release") != (operation != "ps") {
			t.Fatal(out.String())
		}
	}
}

// TestCustomMigrationHelp keeps a copied deployment command on the selected
// binding, since a bare deploy always builds from the Project's source.
func TestCustomMigrationHelp(t *testing.T) {
	for _, mode := range []string{"custom", "persisted-custom", "portable"} {
		t.Run(mode, func(t *testing.T) {
			selection := setupEscapedAppTarget(t, mode)
			path, command := "deploy/production.yml", "forj use production deploy"
			if mode == "portable" {
				path, command = "forj.deploy.yml", "forj deploy"
			}
			binding, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, append(binding, "migrations: [migrate_app]\n"...), 0600); err != nil {
				t.Fatal(err)
			}
			var out strings.Builder
			cmd, handled, err := Dispatch(append(selection, "up", "--help"), &out)
			if err != nil || cmd != nil || !handled || !strings.Contains(out.String(), "Use "+command+" to run migrations") {
				t.Fatalf("migration guidance: %v, %v, %v, %s", cmd, handled, err, out.String())
			}
			if cmd, handled, err := Dispatch(strings.Fields(strings.TrimPrefix(command, "forj ")+" --help"), io.Discard); err != nil || !handled || cmd != nil {
				t.Fatalf("copying %s: %v, %v, %v", command, cmd, handled, err)
			}
		})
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

// TestPortableDatabaseEnvironment preserves bundle settings without loading development database values.
func TestPortableDatabaseEnvironment(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PATH", t.TempDir())
	t.Setenv("DOCKER_CONTEXT", "fixture")
	t.Setenv("ADMIN_DB_HOST", "development")
	files := map[string]string{
		"forj.deploy.yml": compose.GeneratedHeader + deploymentFixture + "migrations: [migrate_admin]\n",
		"compose.yml":     compose.GeneratedHeader + "DB_HOST: " + compose.FileValue("ADMIN_DB_HOST"),
		"production.env":  "ADMIN_DB_HOST=production-db\n",
	}
	for path, body := range files {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cmd, handled, err := Dispatch([]string{"ps"}, io.Discard)
	if cmd == nil || !handled || err != nil {
		t.Fatalf("bundle inspection: %v, %v, %v", cmd, handled, err)
	}
	if !slices.Contains(cmd.Env, "ADMIN_DB_HOST=production-db") || slices.Contains(cmd.Env, "ADMIN_DB_HOST=development") {
		t.Fatal("bundle did not isolate database settings")
	}
	if err := os.WriteFile("forj.deploy.yml", []byte(deploymentFixture), 0600); err != nil {
		t.Fatal(err)
	}
	cmd, handled, err = Dispatch([]string{"ps"}, io.Discard)
	if cmd == nil || !handled || err != nil || !slices.Contains(cmd.Env, "ADMIN_DB_HOST=development") {
		t.Fatalf("operator-owned binding settings: %v, %v, %v", cmd, handled, err)
	}
}

// TestDeploymentUnattendedCompletions keeps partially entered commands safe and useful without Docker.
func TestDeploymentUnattendedCompletions(t *testing.T) {
	setupManagedHelp(t)
	if err := targets.Select(targets.Selection{Name: "qa-eu", Project: "shop-qa-eu", Context: "fixture", Daemon: "saved"}); err != nil {
		t.Fatal(err)
	}
	if got, handled := Completions([]string{"--no-interaction"}); handled || len(got) != 0 {
		t.Fatalf("implicit automation completion: %v, %v", got, handled)
	}
	if err := os.Mkdir("deploy", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("deploy/qa.yml", []byte(deploymentFixture), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want []string
		omit string
	}{
		{[]string{"use", "qa"}, []string{"ps", "down", "about", "--no-interaction"}, ""},
		{[]string{"use", "qa", "--no-interaction"}, []string{"ps", "down", "about"}, "--no-interaction"},
		{[]string{"use", "qa", "--no-interaction", "logs"}, []string{"--tail", "--since", "-f"}, "--no-interaction"},
	} {
		got, handled := Completions(tc.args)
		if !handled {
			t.Fatalf("%v fell through", tc.args)
		}
		for _, want := range tc.want {
			if !slices.Contains(got, want) {
				t.Errorf("%v missing %s: %v", tc.args, want, got)
			}
		}
		if tc.omit != "" && slices.Contains(got, tc.omit) {
			t.Errorf("%v included %s: %v", tc.args, tc.omit, got)
		}
	}
}

// TestSavedDeploymentRecoveryHints keeps source and runtime suggestions on their selected target.
func TestSavedDeploymentRecoveryHints(t *testing.T) {
	setupManagedHelp(t)
	if err := targets.Select(targets.Selection{Name: "qa-eu", Project: "shop-qa-eu", Context: "fixture", Daemon: "saved"}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		target string
		deploy string
		up     string
	}{
		{"staging", "forj deploy --target staging", "forj use staging up"},
		{"qa-eu", "forj deploy --target qa-eu", "forj use qa-eu up"},
		{"", "forj deploy", "forj up"},
	} {
		d := selectedDeployment{mode: managedDeployment, target: tc.target}
		if err := d.validateOperation([]string{"deploy"}); err == nil || !strings.Contains(err.Error(), tc.deploy) || !strings.Contains(err.Error(), tc.up) {
			t.Fatalf("%q lost recovery target: %v", tc.target, err)
		}
	}
}

// TestDeploymentOperationPolicyOptions keeps advertised options executable and unknown commands unprivileged.
func TestDeploymentOperationPolicyOptions(t *testing.T) {
	for _, tc := range []struct {
		name  string
		flags []string
	}{
		{"up", []string{"--build", "--pull", "--scale", "--wait-timeout"}},
		{"deploy", []string{"--build", "--pull", "--scale", "--wait-timeout"}},
		{"ps", []string{"-a", "--all", "--format", "-q", "--quiet"}},
		{"logs", []string{"-f", "--follow", "--tail", "--since"}},
		{"restart", nil}, {"stop", nil}, {"start", nil}, {"down", nil}, {"about", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			policy, _ := operationPolicy(tc.name)
			if got := policy.appendFlags(nil); !slices.Equal(got, tc.flags) {
				t.Fatalf("options = %q, want %q", got, tc.flags)
			}
			d := selectedDeployment{}
			for _, flag := range tc.flags {
				args := []string{tc.name, flag}
				option, _ := policy.flag(flag)
				if option.takesValue {
					args = append(args, "1")
				}
				if err := d.validateOperation(args); err != nil {
					t.Errorf("advertised option %q: %v", args, err)
				}
			}
			if got := d.completions(); isDeploymentOperation(tc.name) && !slices.Contains(got, tc.name) {
				t.Errorf("operation missing from completion: %q", got)
			}
		})
	}
	seen := make(map[string]bool)
	for _, op := range deploymentOperations {
		if seen[op.name] || op.summary == "" {
			t.Errorf("duplicate or undocumented operation %q", op.name)
		}
		seen[op.name] = true
	}
}
