package cli

import (
	"bytes"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"goforj.dev/command"
	"goforj.dev/internal/cmd"
	"goforj.dev/internal/deploy/targets"
)

// TestTargetHelp reads the private selection with no Docker executable available.
func TestTargetHelp(t *testing.T) {
	t.Setenv("CI", "")
	t.Chdir(t.TempDir())
	t.Setenv("FORJ_CONFIG_DIR", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	var out bytes.Buffer
	if printTargetHelp(&out) != "" || !strings.Contains(out.String(), "Current target: local") || strings.Contains(out.String(), "use the selected target") {
		t.Fatalf("unexpected local help: %s", out.String())
	}
	writeDiscoveryFile(t, ".goforj.yml", "project_name: Shop\nmodule_name: example.org/shop\n")
	writeDiscoveryFile(t, "deploy.yaml", "targets:\n  production:\n    host: private-user@private-host\n")
	out.Reset()
	if printTargetHelp(&out) != "" || !strings.Contains(out.String(), "forj deploy targets production") || strings.Contains(out.String(), "private-") {
		t.Fatalf("missing deployment destination or exposed host in local help: %s", out.String())
	}
	if err := targets.Select(targets.Selection{Name: "production", Project: "shop-production", Host: "private-user@private-host", Daemon: "private-daemon"}); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if printTargetHelp(&out) != "production" {
		t.Fatal("active target was not reported")
	}
	for _, want := range []string{"Current target: production", "Always local", "make:*", "backup:*", "route:list", "forj use local", "deploy, deploy:status", "deploy:settings", "deploy:unroute", "deploy:rollback", "forj use NAME ps", "forj deploy --target NAME --dry-run"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("help missing %q: %s", want, out.String())
		}
	}
	if !strings.HasSuffix(out.String(), "\n\n") {
		t.Fatal("target summary runs into the command catalog")
	}
	for line := range strings.Lines(out.String()) {
		if len(strings.TrimSuffix(line, "\n")) > 80 {
			t.Errorf("target summary wraps in an 80-column terminal: %s", line)
		}
	}
	if strings.Contains(out.String(), "private-") {
		t.Fatalf("help disclosed transport details: %s", out.String())
	}
	for _, config := range []string{
		"targets:\n  production:\n    context: changed\n",
		"targets: {}\n",
		"targets: [malformed]\n",
	} {
		writeDiscoveryFile(t, "deploy.yaml", config)
		out.Reset()
		if printTargetHelp(&out) != "production" || !strings.Contains(out.String(), "WARNING: selected destination unavailable or changed") {
			t.Fatalf("stale destination appeared healthy: %s", out.String())
		}
		if strings.Contains(out.String(), "deploy:rollback") || strings.Contains(out.String(), "private-") {
			t.Fatalf("stale help advertised recovery or private details: %s", out.String())
		}
	}
	writeDiscoveryFile(t, "deploy.yaml", "targets: {}\n")
	if err := targets.Select(targets.Selection{Name: "custom", Project: "shop-custom", Binding: "custom.yml", Context: "fixture", Daemon: "test"}); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if printTargetHelp(&out) != "custom" || !strings.Contains(out.String(), "Current target: custom") || strings.Contains(out.String(), "deploy:rollback") {
		t.Fatalf("custom target advertised managed recovery: %s", out.String())
	}
	t.Setenv("CI", "true")
	out.Reset()
	if printTargetHelp(&out) != "NAME" || strings.Contains(out.String(), "custom") || !strings.Contains(out.String(), "forj use NAME ps") {
		t.Fatalf("CI help inherited a personal target: %s", out.String())
	}
}

// TestTargetHelpInvalidSelection avoids misrepresenting an unreadable selection as local.
func TestTargetHelpInvalidSelection(t *testing.T) {
	t.Setenv("CI", "")
	t.Chdir(t.TempDir())
	t.Setenv("FORJ_CONFIG_DIR", "relative")
	var out bytes.Buffer
	if printTargetHelp(&out) != "NAME" || !strings.Contains(out.String(), "Current target: unavailable") {
		t.Fatalf("unexpected help: %s", out.String())
	}
}

// TestSelectedPartialHelp keeps partial catalogs useful even for Apps named like lifecycle commands.
func TestSelectedPartialHelp(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PATH", t.TempDir())
	writeDiscoveryFile(t, "go.mod", "module example.com/shop\n")
	apps := []string{"app", "admin", "stop"}
	for _, app := range apps {
		writeSourceApp(t, app)
		root := "app/" + app + "/root.go"
		if app == "app" {
			root = "app/root.go"
		}
		writeDiscoveryFile(t, root, "package app\ntype RootCmd struct{ Missing missing.Cmd `cmd:\"\"` }")
	}
	out := captureStdout(t, func() {
		previous := os.Stderr
		os.Stderr = os.Stdout
		defer func() { os.Stderr = previous }()
		printSourceAppCatalogs(apps, "qa")
	})
	for _, app := range apps {
		if !strings.Contains(out, "For deployed help, run forj use qa -- "+app+" --help") {
			t.Errorf("missing deployed hint for %s: %s", app, out)
		}
	}
	if strings.Contains(out, "go run") {
		t.Fatal("selected help suggested running a local binary")
	}
}

// TestActiveTargetCompletions keeps runtime operations and local App generators visible together.
func TestActiveTargetCompletions(t *testing.T) {
	t.Setenv("CI", "")
	t.Chdir(t.TempDir())
	t.Setenv("FORJ_CONFIG_DIR", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	writeSourceApp(t, "admin")
	writeDiscoveryFile(t, "go.mod", "module example.com/sample\n")
	writeDiscoveryFile(t, "deploy.yaml", "targets:\n  production:\n    host: operator@example.com\n")
	writeDiscoveryFile(t, "app/admin/root.go", "package admin\nimport (\"goforj.dev/command\"; \"goforj.dev/makecmd\")\ntype RootCmd struct{ Make makecmd.ControllerCmd; PS PSCmd }; func (r *RootCmd) CommandList() []command.Definition { return []command.Definition{&r.Make, &r.PS} }; type PSCmd struct{ Custom bool `help:\"App flag\"` }; func (*PSCmd) Signature() string { return `name:\"ps\" help:\"Inspect App state\"` }")
	if err := targets.Select(targets.Selection{Name: "production", Project: "shop-production", Host: "operator@example.com", Daemon: "test-daemon"}); err != nil {
		t.Fatal(err)
	}
	root := &cmd.RootCmd{}
	app := command.New("goforj")
	app.Root(&root.RootCmd)
	app.Add(root.CommandList()...)
	model, err := app.Describe()
	if err != nil {
		t.Fatal(err)
	}
	previous := cliNativeCommandNames
	cliNativeCommandNames = nativeCommandNames(&model)
	t.Cleanup(func() { cliNativeCommandNames = previous })
	for _, test := range []struct {
		words []string
		want  string
	}{
		{[]string{"do"}, "down"},
		{[]string{"lo"}, "logs"},
		{[]string{"a"}, "about"},
		{[]string{"env:"}, "env:init"},
		{[]string{"admin", "make:"}, "make:controller"},
		{[]string{"admin", "ps", "--c"}, "--custom"},
		{[]string{"logs", "--t"}, "--tail"},
		{[]string{"ps", "--a"}, "--all"},
		{[]string{"use", "production", "logs", "--t"}, "--tail"},
		{[]string{"use", "production", "--no-interaction", "r"}, "restart"},
	} {
		if got := completions(&model, test.words, true); !slices.Contains(got, test.want) {
			t.Errorf("completions(%q) = %q, missing %q", test.words, got, test.want)
		}
	}
	for _, args := range [][]string{{"admin", "do"}, {"admin", "down", "--"}} {
		if got := completions(&model, args, true); slices.Contains(got, "down") || slices.Contains(got, "--help") {
			t.Errorf("suggested stack removal for a single App: %v", got)
		}
	}
	out := captureStdout(t, func() {
		if !printSourceHelp([]string{"admin", "ps", "--help"}) {
			t.Fatal("App-owned ps help was not handled from source")
		}
	})
	if !strings.Contains(out, "--custom") || strings.Contains(out, "--all") {
		t.Fatalf("scoped help used the framework command: %s", out)
	}
	t.Setenv("CI", "true")
	if got := completions(&model, []string{"ab"}, false); slices.Contains(got, "about") {
		t.Errorf("CI suggested a command from a private selection: %v", got)
	}
	if got := completions(&model, []string{"use", ""}, true); !slices.Equal(got, []string{"--help", "production"}) {
		t.Errorf("CI must offer only explicit destinations: %v", got)
	}
}

// TestRootHelpShowsStaleTargetFirst makes the offline warning visible before the command catalog.
func TestRootHelpShowsStaleTargetFirst(t *testing.T) {
	t.Setenv("CI", "")
	t.Chdir(t.TempDir())
	t.Setenv("FORJ_CONFIG_DIR", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	writeDiscoveryFile(t, ".goforj.yml", "project_name: Shop\nmodule_name: example.org/shop\n")
	writeDiscoveryFile(t, "go.mod", "module example.org/shop\n")
	writeDiscoveryFile(t, "deploy.yaml", "targets:\n  production:\n    context: changed\n")
	if err := targets.Select(targets.Selection{Name: "production", Project: "shop-production", Context: "original", Daemon: "private-daemon"}); err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestGeneratedShellSourceHelp$")
	child.Env = append(os.Environ(), "FORJ_TEST_SHELL_HELP_ARGS=--help")
	out, err := child.CombinedOutput()
	if err != nil {
		t.Fatalf("root help: %v\n%s", err, out)
	}
	text := string(out)
	target := strings.Index(text, "Current target: production")
	warning := strings.Index(text, "WARNING: selected destination unavailable or changed")
	catalog := strings.Index(text, "Show service logs in the current target")
	if target < 0 || warning < target || catalog < warning {
		t.Fatalf("selected target warning must precede the command catalog: %s", text)
	}
	if strings.Contains(text, "private-daemon") || strings.Contains(text, "original") {
		t.Fatalf("help disclosed transport details: %s", text)
	}
	if _, err := os.Stat(".env"); !os.IsNotExist(err) {
		t.Fatalf("root help initialized .env: %v", err)
	}
}

// TestOneOffReleaseCLI verifies the native parser never redirects a one-off
// release to the saved selection, even when help and completion run offline.
func TestOneOffReleaseCLI(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PATH", t.TempDir())
	t.Setenv("CI", "")
	t.Setenv("FORJ_CONFIG_DIR", t.TempDir())
	writeDiscoveryFile(t, ".goforj.yml", "project_name: shop\nmodule_name: example.org/shop\nrender:\n  components: [cli, web_api]\n")
	writeDiscoveryFile(t, "go.mod", "module example.org/shop\n")
	writeDiscoveryFile(t, "deploy.yaml", "targets:\n  production:\n    context: live\n  staging:\n    host: ops@stage\n")
	saved := targets.Selection{Name: "production", Project: "shop-production", Context: "live", Daemon: "pinned"}
	if err := targets.Select(saved); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args, want string
		fail       bool
	}{
		{"deploy:status --help", "forj use staging deploy:status [options]", false},
		{"deploy:listen --help", "forj use staging deploy:listen OWNER/REPOSITORY [options]", false},
		{"deploy:settings --help", "forj use staging deploy:settings --out DIR [options]", false},
		{"help deploy:rollback", "Confirm changes to staging without prompting", false},
		{"deploy --dry-run --json", `"target":"staging"`, false},
		{"deploy --target=production --dry-run", "already selects the target", true},
		{"deploy --host other --dry-run", "--host conflicts", true},
	} {
		child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestGeneratedShellSourceHelp$")
		child.Env = append(os.Environ(), "FORJ_TEST_SHELL_HELP_ARGS=use\nstaging\n"+strings.ReplaceAll(tc.args, " ", "\n"))
		out, err := child.CombinedOutput()
		if (err != nil) != tc.fail || !strings.Contains(string(out), tc.want) || strings.Contains(string(out), "forj use production") {
			t.Errorf("%s: %v\n%s", tc.args, err, out)
		}
		if strings.Contains(tc.args, "help") && strings.Contains(string(out), "--target") {
			t.Errorf("help offered a conflicting target: %s", out)
		}
	}
	if active, err := targets.Active(); err != nil || active != saved {
		t.Fatalf("one-off command changed selection: %v, %v", active, err)
	}
}
