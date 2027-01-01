package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"goforj.dev/command"
	"goforj.dev/internal/cmd"
	"goforj.dev/internal/compose"
)

// TestCompletionNativeGrammar checks public grammar without a generated Project.
func TestCompletionNativeGrammar(t *testing.T) {
	t.Chdir(t.TempDir())
	root := &cmd.RootCmd{}
	a := command.New("goforj")
	a.Version("test")
	a.Root(&root.RootCmd)
	a.Add(root.CommandList()...)
	model, err := a.Describe()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ words, want []string }{
		{nil, nil},
		{[]string{"comple"}, []string{"completion"}},
		{[]string{"completion", ""}, []string{"bash", "zsh"}},
		{[]string{"completion", "z"}, []string{"zsh"}},
		{[]string{"build", "--ti"}, []string{"--timings"}},
		{[]string{"build", "--", "--ti"}, nil},
		{[]string{"--ver"}, []string{"--version"}},
		{[]string{"--dev"}, nil},
		{[]string{"hello:world"}, nil},
		{[]string{"unknown", "--"}, nil},
	} {
		if got := completions(&model, tc.words, false); !slices.Equal(got, tc.want) {
			t.Errorf("%q = %q, want %q", tc.words, got, tc.want)
		}
	}
	for _, invalid := range []string{"", "a b", "cmd\nnext", "$(echo bad)", "a\x1b[0m"} {
		if validCandidate(invalid) {
			t.Errorf("unsafe completion %q", invalid)
		}
	}
}

// TestManagedDeploymentTargetCompletions uses validated shared targets without Docker or custom bindings.
func TestManagedDeploymentTargetCompletions(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PATH", t.TempDir())
	t.Setenv("FORJ_CONFIG_DIR", t.TempDir())
	writeDiscoveryFile(t, "deploy.yaml", "targets:\n  staging:\n    context: fixture\n  production:\n    host: ops@example.com\n")
	writeDiscoveryFile(t, "deploy/custom.yml", deploymentCompletionFixture)
	root := &cmd.RootCmd{}
	app := command.New("goforj")
	app.Root(&root.RootCmd)
	app.Add(root.CommandList()...)
	model, err := app.Describe()
	if err != nil {
		t.Fatal(err)
	}
	before, err := app.Describe()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ words, want []string }{
		{[]string{"use", "staging", "deploy:status", "--"}, []string{"--help", "--json", "--logs"}},
		{[]string{"use", "staging", "deploy", "--dry"}, []string{"--dry-run"}},
		{[]string{"use", "staging", "deploy", "--target="}, nil},
		{[]string{"use", "staging", "deploy", "--target", ""}, nil},
		{[]string{"use", "staging", "--no-interaction", "deploy:rollback", "--no"}, nil},
	} {
		if got := completions(&model, tc.words, false); !slices.Equal(got, tc.want) {
			t.Errorf("%q = %q, want %q", tc.words, got, tc.want)
		}
	}
	for _, node := range model.Commands {
		if node.Name != "deploy" && !strings.HasPrefix(node.Name, "deploy:") {
			continue
		}
		if !slices.ContainsFunc(node.Flags, func(input command.Input) bool { return input.Name == "target" }) {
			if got := completions(&model, []string{node.Name, "--target", ""}, false); len(got) > 0 {
				t.Errorf("%s invented target choices: %v", node.Name, got)
			}
			if got := completions(&model, []string{node.Name, "--target=s"}, false); len(got) > 0 {
				t.Errorf("%s invented an inline target flag: %v", node.Name, got)
			}
			continue
		}
		for _, tc := range []struct{ words, want []string }{
			{[]string{node.Name, "--target", ""}, []string{"production", "staging"}},
			{[]string{node.Name, "--target", "s"}, []string{"staging"}},
			{[]string{node.Name, "--target="}, []string{"--target=production", "--target=staging"}},
			{[]string{node.Name, "--target=s"}, []string{"--target=staging"}},
			{[]string{node.Name, "--target", "local"}, nil},
			{[]string{node.Name, "--target", "custom"}, nil},
			{[]string{node.Name, "--target", "$(bad)"}, nil},
			{[]string{node.Name, "--target", "staging", ""}, nil},
			{[]string{node.Name, "--", "--target", ""}, nil},
		} {
			if got := completions(&model, tc.words, false); !slices.Equal(got, tc.want) {
				t.Errorf("%q = %q, want %q", tc.words, got, tc.want)
			}
		}
	}
	if !reflect.DeepEqual(model, before) {
		t.Fatal("completion mutated the original command metadata")
	}
	for _, words := range [][]string{
		{"deploy", "--host", "--target", ""},
		{"deploy", "--host", "--target=s"},
		{"deploy", "--target", "staging", "--host", ""},
		{"deploy:render", "--tar"},
	} {
		if got := completions(&model, words, false); len(got) > 0 {
			t.Errorf("non-target value %q returned %v", words, got)
		}
	}
	for _, data := range []string{"targets: [", "targets:\n  local:\n    context: fixture\n", "targets:\n  'unsafe name':\n    context: fixture\n"} {
		writeDiscoveryFile(t, "deploy.yaml", data)
		if got := completions(&model, []string{"deploy:status", "--target", ""}, false); len(got) > 0 {
			t.Errorf("invalid config %q returned %v", data, got)
		}
		if got := completions(&model, []string{"deploy", "--target=s"}, false); len(got) > 0 {
			t.Errorf("invalid config %q returned inline choices %v", data, got)
		}
		if got := completions(&model, []string{"deploy:status", "--tar"}, false); !slices.Equal(got, []string{"--target"}) {
			t.Errorf("invalid config hid target flag: %v", got)
		}
	}
	if err := os.Remove("deploy.yaml"); err != nil {
		t.Fatal(err)
	}
	if got := completions(&model, []string{"deploy:status", "--target", ""}, false); len(got) > 0 {
		t.Errorf("missing config returned %v", got)
	}
}

// TestManagedTargetCompletionsPreserveAppFlags keeps App-owned target choices independent of deploy.yaml.
func TestManagedTargetCompletionsPreserveAppFlags(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PATH", t.TempDir())
	t.Setenv("FORJ_CONFIG_DIR", t.TempDir())
	writeDiscoveryFile(t, "deploy.yaml", "targets:\n  staging:\n    context: fixture\n")
	writeSourceApp(t, "app")
	writeDiscoveryFile(t, "go.mod", "module example.com/sample\n")
	writeDiscoveryFile(t, "app/root.go", `package app
import "goforj.dev/command"

// RootCmd registers a command that shares the native deployment prefix.
type RootCmd struct { Status StatusCmd }

// CommandList exposes the App command to source discovery.
func (r *RootCmd) CommandList() []command.Definition { return []command.Definition{&r.Status} }

// StatusCmd owns a target flag with its own choices.
type StatusCmd struct { Target string }

// Define restricts completion to the App's target.
func (c *StatusCmd) Define(cmd *command.Command) {
	cmd.Name("deploy:custom")
	cmd.Flag(&c.Target).In("app-only")
}
`)
	model := &command.Help{}
	for _, tc := range []struct{ words, want []string }{
		{[]string{"deploy:custom", "--target", ""}, []string{"app-only"}},
		{[]string{"deploy:custom", "--target=a"}, []string{"--target=app-only"}},
		{[]string{"deploy:custom", "--target=s"}, nil},
		{[]string{"app", "deploy:custom", "--target", ""}, []string{"app-only"}},
	} {
		if got := completions(model, tc.words, true); !slices.Equal(got, tc.want) {
			t.Errorf("%q = %q, want %q", tc.words, got, tc.want)
		}
	}
}

// TestHelpSpelling keeps help aliases out of App arguments and compiler passthrough.
func TestHelpSpelling(t *testing.T) {
	t.Chdir(t.TempDir())
	writeSourceApp(t, "admin")
	for _, tc := range []struct{ args, want []string }{
		{[]string{"help", "build"}, []string{"build", "--help"}},
		{[]string{"admin", "help", "route:list"}, []string{"admin", "route:list", "--help"}},
		{[]string{"help", "admin", "route:list"}, []string{"admin", "route:list", "--help"}},
		{[]string{"run", "--", "help"}, []string{"run", "--", "help"}},
		{[]string{"make:command", "help"}, []string{"make:command", "help"}},
	} {
		if got := normalizeHelp(tc.args, true); !slices.Equal(got, tc.want) {
			t.Errorf("%q = %q, want %q", tc.args, got, tc.want)
		}
	}
}

// deploymentCompletionFixture keeps completion checks independent of Docker and source discovery.
const deploymentCompletionFixture = `project: shop-prod
files: [compose.yml, production.yml]
env_file: production.env
apps:
  app: {service: api, binary: /app}
  admin: {service: staff, binary: /admin}
`

// TestDeploymentCompletions uses the saved binding without trusting arbitrary names or invoking Docker.
func TestDeploymentCompletions(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("CI", "")
	t.Setenv("PATH", t.TempDir())
	if err := os.MkdirAll("deploy/folder.yml", 0700); err != nil {
		t.Fatal(err)
	}
	fixture := deploymentCompletionFixture + "migrations: [migrate_app, 'unsafe name']\n"
	for _, name := range []string{"production.yml", "preview.yml", "example.yaml", "not valid.yml"} {
		if err := os.WriteFile(filepath.Join("deploy", name), []byte(fixture), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		words []string
		want  []string
	}{
		{[]string{"use", "pr"}, []string{"preview", "production"}},
		{[]string{"use", ""}, []string{"--help", "local", "preview", "production"}},
		{[]string{"use", "production", "a"}, []string{"about", "admin", "app"}},
		{[]string{"use", "production", "--", ""}, []string{"admin", "app"}},
		{[]string{"use", "production", "--", "admin", ""}, []string{"--help", "about"}},
		{[]string{"use", "production", "--", "unknown", ""}, nil},
		{[]string{"use", "production", "--", "admin", "about", ""}, nil},
		{[]string{"use", "production", "d"}, []string{"deploy", "down"}},
		{[]string{"use", "production", "help", "s"}, []string{"start", "stop"}},
		{[]string{"use", "production", "logs", ""}, []string{"--follow", "--help", "--since", "--tail", "-f", "api", "migrate_app", "staff"}},
		{[]string{"use", "production", "up", "--w"}, []string{"--wait-timeout"}},
		{[]string{"use", "production", "ps", "--"}, []string{"--all", "--format", "--help", "--quiet"}},
		{[]string{"use", "production", "stop", "s"}, []string{"staff"}},
		{[]string{"use", "production", "admin", "a"}, []string{"about"}},
		{[]string{"use", "production", "deploy", "--"}, []string{"--help"}},
		{[]string{"use", "production", "admin", "run", ""}, nil},
		{[]string{"use", "production", "unknown", ""}, nil},
		{[]string{"use", "missing", ""}, nil},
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
}

// TestDeploymentOfflineCompletions keeps shared target and portable bundle suggestions distinct.
func TestDeploymentOfflineCompletions(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PATH", t.TempDir())
	t.Setenv("FORJ_CONFIG_DIR", t.TempDir())
	t.Setenv("CI", "")
	if err := os.WriteFile("deploy.yaml", []byte("targets:\n  qa-eu:\n    context: fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("forj.deploy.yml", []byte(compose.GeneratedHeader+deploymentCompletionFixture+"host: ops@host\nmigrations: [migrate_app]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	managed := []string{"deploy", "deploy:ci", "deploy:listen", "deploy:rollback", "deploy:settings", "deploy:status", "deploy:unroute", "down"}
	for _, words := range [][]string{{"use", "qa-eu", "d"}, {"use", "qa-eu", "help", "d"}} {
		if got := completions(nil, words, false); !slices.Equal(got, managed) {
			t.Errorf("shared target completion %v: %v", words, got)
		}
	}
	if got := completions(nil, []string{"d"}, false); !slices.Equal(got, []string{"deploy", "down"}) {
		t.Errorf("bundle completion: %v", got)
	}
	if got := completions(nil, []string{"use", "qa-eu", "--no-interaction", "r"}, false); !slices.Equal(got, []string{"restart"}) {
		t.Errorf("unattended target completion: %v", got)
	}
}

// TestCompletionExplicitSourceApp keeps native-named Apps discoverable without executing them.
func TestCompletionExplicitSourceApp(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PATH", t.TempDir())
	previous := cliNativeCommandNames
	t.Cleanup(func() { cliNativeCommandNames = previous })
	cliNativeCommandNames = []string{"deploy"}
	writeSourceApp(t, "deploy")
	writeDiscoveryFile(t, "go.mod", "module example.org/sample\n")
	writeDiscoveryFile(t, "app/deploy/root.go", "package deploy\ntype RootCmd struct{ About AboutCmd `cmd:\"\"` }\ntype AboutCmd struct{}\n// Signature keeps the fixture command discoverable from source.\nfunc (*AboutCmd) Signature() string { return `name:\"about\"` }")
	root := &command.Help{Commands: []command.Help{{Name: "deploy"}}}
	for _, tc := range []struct{ words, want []string }{
		{[]string{""}, []string{"--", "app", "deploy", "help"}},
		{[]string{"--", "de"}, []string{"deploy"}},
		{[]string{"--", "deploy", ""}, []string{"about", "deploy"}},
		{[]string{"--", "deploy", "about", "--h"}, []string{"--help"}},
		{[]string{"deploy", "about", ""}, nil},
		{[]string{"--", "missing", ""}, nil},
		{[]string{"--", "deploy", "about", "--", ""}, nil},
	} {
		if got := completions(root, tc.words, true); !slices.Equal(got, tc.want) {
			t.Errorf("%q: got %q, want %q", tc.words, got, tc.want)
		}
	}
}
