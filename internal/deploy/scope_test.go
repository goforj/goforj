package deploy

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"goforj.dev/internal/compose"
	"goforj.dev/internal/deploy/targets"
)

// TestRuntimeCommand distinguishes source commands from runtime commands before any target lookup.
func TestRuntimeCommand(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("cmd/admin", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("cmd", "admin", "main.go"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir("bin", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("bin", "worker"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		args []string
		want bool
	}{
		{nil, false},
		{[]string{"--help"}, false},
		{[]string{"--dev", "--help"}, false},
		{[]string{"help", "about"}, true},
		{[]string{"help", "build"}, false},
		{[]string{"help", "admin", "migrate"}, true},
		{[]string{"admin", "--help"}, true},
		{[]string{"resources:migrate", "--apply"}, false},
		{[]string{"backup:plan", "--help"}, false},
		{[]string{"help", "backup:plan"}, false},
		{[]string{"admin", "backup:create"}, false},
		{[]string{"admin", "backup:plan", "--help"}, false},
		{[]string{"help", "admin", "backup:plan"}, false},
		{[]string{"admin", "help", "backup:plan"}, false},
		{[]string{"--dev=false", "admin", "backup:plan"}, false},
		{[]string{"worker", "backup:plan", "--help"}, false},
		{[]string{"--unknown", "backup:plan"}, true},
		{[]string{"backup:unknown"}, false},
		{[]string{"backup"}, true},
		{[]string{"__complete", ""}, false},
		{[]string{"about"}, true},
		{[]string{"--debug", "about"}, true},
		{[]string{"--unknown", "build"}, true},
		{[]string{"-x", "about"}, true},
		{[]string{"--dev=false", "build"}, false},
		{[]string{"dev"}, false},
		{[]string{"run"}, false},
		{[]string{"new"}, false},
		{[]string{"make:controller", "Reports"}, false},
		{[]string{"env:set", "TOKEN", "value"}, false},
		{[]string{"project:describe"}, false},
		{[]string{"atlas:mcp"}, false},
		{[]string{"build:api-index"}, false},
		{[]string{"openapi:validate"}, false},
		{[]string{"test:render"}, false},
		{[]string{"test:event-pipeline"}, true},
		{[]string{"use", "production"}, false},
		{[]string{"deploy", "--dry-run"}, false},
		{[]string{"deploy:rollback"}, false},
		{[]string{"host:provision"}, false},
		{[]string{"up"}, true},
		{[]string{"down"}, true},
		{[]string{"ps"}, true},
		{[]string{"logs", "-f"}, true},
		{[]string{"start"}, true},
		{[]string{"stop"}, true},
		{[]string{"restart"}, true},
		{[]string{"route:list"}, true},
		{[]string{"migrate"}, true},
		{[]string{"reports:sync"}, true},
		{[]string{"admin", "make:controller", "Reports"}, false},
		{[]string{"admin", "reports:sync"}, true},
		{[]string{"unknown", "reports:sync"}, true},
		{[]string{"reports:sync", "build"}, true},
		{[]string{"--", "app", "build"}, false},
		{[]string{"--", "app", "make:controller", "Reports"}, false},
		{[]string{"--", "app", "about"}, true},
		{[]string{"--", "app"}, true},
		{[]string{"--", "logs", "--help"}, true},
		{[]string{"--", "logs", "-h"}, true},
		{[]string{"--", "logs", "help"}, true},
		{[]string{"--", "build", "--help"}, true},
		{[]string{"--", "build", "help", "backup:plan"}, false},
	} {
		if got := runtimeCommand(test.args); got != test.want {
			t.Errorf("runtimeCommand(%q) = %v, want %v", test.args, got, test.want)
		}
	}
}

// setupEscapedAppTarget provides executable Docker responses for every deployment selection mode.
func setupEscapedAppTarget(t *testing.T, mode string) []string {
	t.Helper()
	host := fakeHost(t, `
"exec -i")
 if test "$4" = /bin/sh; then printf '%s:0' "$7" > token; fi
 printf '%s\n' "$*" ;;
"exec BBBB") /bin/cat token;;
`)
	binding := "project: shop-production\nfiles: [compose.yml]\napps:\n"
	config := "project_name: shop\nmodule_name: example.com/shop\nrender:\n  components: [cli, web_api]\napps:\n"
	for _, name := range []string{"app", "build", "logs", "run", "new", "render", "help", "completion", "use", "admin"} {
		binding += "  " + name + ": {service: app, binary: /" + name + "}\n"
		if name != "app" {
			config += "  " + name + ":\n    components: [cli, web_api]\n"
		}
		if err := os.MkdirAll(filepath.Join("cmd", name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join("cmd", name, "main.go"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(".goforj.yml", []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(mode, "managed") {
		host.record.History.Active.Binding = deploymentHeader + strings.Replace(binding, "files: [compose.yml]", "files: [compose.yaml]\nenv_file: .env", 1)
		writeFakeHost(t, host)
	} else {
		if err := os.Remove("deploy.yaml"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir("deploy", 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile("deploy/production.yml", []byte(binding), 0600); err != nil {
			t.Fatal(err)
		}
		if mode == "portable" {
			if err := os.WriteFile("forj.deploy.yml", []byte(binding), 0600); err != nil {
				t.Fatal(err)
			}
			return nil
		}
	}
	if strings.HasPrefix(mode, "persisted") {
		if _, _, err := captureUseOutput(t, func() error { return (&UseCmd{Target: "production"}).Run(t.Context()) }); err != nil {
			t.Fatal(err)
		}
		return nil
	}
	return []string{"use", "production"}
}

// TestEscapedAppHelpScope executes App help on its deployment and preserves local source ownership.
func TestEscapedAppHelpScope(t *testing.T) {
	for _, mode := range []string{"portable", "custom", "persisted-custom", "managed", "persisted-managed"} {
		t.Run(mode, func(t *testing.T) {
			selection := setupEscapedAppTarget(t, mode)
			for _, name := range []string{"build", "logs", "run", "new", "render", "help", "completion", "use"} {
				for _, help := range []string{"--help", "-h", "help"} {
					args := append(slices.Clone(selection), "--", name, help)
					var out bytes.Buffer
					cmd, handled, err := Dispatch(args, &out)
					if !handled || err != nil {
						t.Fatalf("%q: handled=%v, error=%v", args, handled, err)
					}
					if cmd != nil {
						cmd.Stdout = &out
						if err := cmd.Run(); err != nil {
							t.Fatalf("%q: %v", args, err)
						}
					}
					if !strings.Contains(out.String(), "/"+name+" "+help+"\n") {
						t.Fatalf("%q did not execute deployed App: %q", args, out.String())
					}
				}
			}
			if !strings.HasPrefix(mode, "persisted") {
				return
			}
			for _, args := range [][]string{{"build", "--help"}, {"help", "build"}, {"--", "app", "build"}, {"--", "logs", "backup:plan"}} {
				if cmd, handled, err := Dispatch(args, io.Discard); cmd != nil || handled || err != nil {
					t.Errorf("local source %q: cmd=%v, handled=%v, error=%v", args, cmd, handled, err)
				}
			}
			t.Setenv("FORJ_FAKE_DAEMON", "changed")
			for _, help := range []string{"--help", "-h", "help"} {
				if cmd, handled, err := Dispatch([]string{"--", "logs", help}, io.Discard); cmd != nil || !handled || err == nil {
					t.Errorf("failed target help fell back locally: cmd=%v, handled=%v, error=%v", cmd, handled, err)
				}
			}
			if err := targets.Select(targets.Selection{}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestDeploymentOnlySelector protects framework commands after a branch
// switch removes an App that still exists on the selected deployment.
func TestDeploymentOnlySelector(t *testing.T) {
	for _, mode := range []string{"persisted-managed", "persisted-custom"} {
		t.Run(mode, func(t *testing.T) {
			setupEscapedAppTarget(t, mode)
			if err := os.Remove("cmd/admin/main.go"); err != nil {
				t.Fatal(err)
			}
			for _, args := range [][]string{
				{"admin", "backup:restore", "--help"}, {"help", "admin", "backup:plan"},
				{"admin", "help", "build"}, {"admin", "--dev", "make:controller"},
			} {
				cmd, handled, err := Dispatch(args, io.Discard)
				if cmd != nil || !handled || err == nil || !strings.Contains(err.Error(), "runs locally") || !strings.Contains(err.Error(), "forj use production -- admin --help") {
					t.Errorf("ambiguous command %q reached runtime consent: %v", args, err)
				}
			}
			for _, args := range [][]string{
				{"use", "production", "--no-interaction", "--", "admin", "backup:plan"},
				{"use", "production", "--no-interaction", "admin", "build"},
				{"admin", "--help"},
			} {
				var out bytes.Buffer
				cmd, handled, err := Dispatch(args, &out)
				if cmd != nil {
					cmd.Stdout = &out
					err = cmd.Run()
				}
				if !handled || err != nil || !strings.Contains(out.String(), "/admin "+args[len(args)-1]) {
					t.Errorf("deployed App lost %q: %s, %v", args, out.String(), err)
				}
			}
		})
	}
}

// TestExplicitSourceCommand keeps one-shot source commands separate from explicitly selected App commands.
func TestExplicitSourceCommand(t *testing.T) {
	for _, test := range []struct {
		args []string
		want bool
	}{
		{nil, false},
		{[]string{"build"}, true},
		{[]string{"backup:plan", "--help"}, true},
		{[]string{"help", "backup:plan"}, true},
		{[]string{"--dev", "backup:create"}, true},
		{[]string{"admin", "backup:create"}, false},
		{[]string{"--", "app", "backup:create"}, false},
		{[]string{"dev"}, true},
		{[]string{"run"}, true},
		{[]string{"make:controller", "Reports"}, true},
		{[]string{"--dev=false", "build"}, true},
		{[]string{"help", "build"}, true},
		{[]string{"build", "--help"}, true},
		{[]string{"help"}, false},
		{[]string{"--help"}, false},
		{[]string{"deploy"}, false},
		{[]string{"completion", "--help"}, false},
		{[]string{"help", "use"}, false},
		{[]string{"app", "build"}, false},
		{[]string{"admin", "make:controller", "Reports"}, false},
		{[]string{"--", "app", "build"}, false},
		{[]string{"help", "app", "build"}, false},
		{[]string{"help", "build", "--", "about"}, false},
		{[]string{"reports:sync", "build"}, false},
	} {
		if got := explicitSourceCommand(test.args); got != test.want {
			t.Errorf("explicitSourceCommand(%q) = %v, want %v", test.args, got, test.want)
		}
	}
}

// TestBackupOwnershipBeforeTargetLookup protects local backups even when the selected target cannot load.
func TestBackupOwnershipBeforeTargetLookup(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("FORJ_CONFIG_DIR", "relative-invalid-directory")
	if err := os.MkdirAll("cmd/admin", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("cmd/admin/main.go", nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"backup:plan", "--help"}, {"help", "backup:plan"},
		{"backup:create"}, {"admin", "backup:create"},
		{"admin", "backup:plan", "--help"}, {"help", "admin", "backup:plan"},
	} {
		cmd, handled, err := Dispatch(args, io.Discard)
		if cmd != nil || handled || err != nil {
			t.Errorf("local backup %q: cmd=%v, handled=%v, error=%v", args, cmd, handled, err)
		}
	}
	for _, args := range [][]string{
		{"use", "production", "backup:create"},
		{"use", "production", "--no-interaction", "backup:plan", "--help"},
		{"use", "production", "help", "backup:plan"},
	} {
		cmd, handled, err := Dispatch(args, io.Discard)
		if cmd != nil || !handled || err == nil || !strings.Contains(err.Error(), "runs locally") {
			t.Errorf("one-shot backup %q: cmd=%v, handled=%v, error=%v", args, cmd, handled, err)
		}
	}
}

// TestExplicitAppOwnsBackupNames preserves runtime commands after deliberate one-shot App selection.
func TestExplicitAppOwnsBackupNames(t *testing.T) {
	fakeHost(t, `
"exec -i") printf '%s:0' "$7" > token; echo selected-app;;
"exec BBBB") /bin/cat token;;
`)
	for _, selector := range [][]string{{"app"}, {"--", "app"}} {
		args := append([]string{"use", "production", "--no-interaction"}, selector...)
		args = append(args, "backup:create")
		var out bytes.Buffer
		cmd, handled, err := Dispatch(args, &out)
		if cmd != nil || !handled || err != nil || out.String() != "selected-app\n" {
			t.Errorf("explicit App backup %q: cmd=%v, handled=%v, error=%v, output=%q", args, cmd, handled, err, out.String())
		}
	}
	calls, err := os.ReadFile("docker.log")
	if err != nil || strings.Count(string(calls), "/app backup:create") != 2 {
		t.Fatalf("App backup did not reach selected App twice: %q, %v", calls, err)
	}
}

// TestScopedDeploymentCommandOwnership requires target lookup before any App command can execute locally.
func TestScopedDeploymentCommandOwnership(t *testing.T) {
	for _, source := range []bool{true, false} {
		t.Run(fmt.Sprint(source), func(t *testing.T) {
			t.Chdir(t.TempDir())
			t.Setenv("FORJ_CONFIG_DIR", "relative-invalid-directory")
			path := "bin/admin"
			if source {
				path = "cmd/admin/main.go"
			}
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, nil, 0700); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"up", "ps", "logs", "start", "stop", "restart", "use", "deploy", "host:provision",
				"deploy:render", "deploy:status", "deploy:settings", "deploy:listen", "deploy:ci", "deploy:rollback", "deploy:unroute"} {
				for _, selector := range [][]string{{"admin"}, {"--", "admin"}} {
					for _, rest := range [][]string{{name}, {name, "--help"}, {name, "-h"}, {"help", name}} {
						args := append(slices.Clone(selector), rest...)
						if !runtimeCommand(args) {
							t.Errorf("App runtime classification lost for %q", args)
						}
						cmd, handled, err := Dispatch(args, io.Discard)
						if cmd != nil || !handled || err == nil {
							t.Errorf("App command %q bypassed target lookup: handled=%v, error=%v", args, handled, err)
						}
					}
				}
			}
		})
	}
}

// TestSelectedAppDeploymentNames preserves App grammar even when the checkout no longer has the deployed App.
func TestSelectedAppDeploymentNames(t *testing.T) {
	for _, mode := range []string{"persisted-managed", "persisted-custom"} {
		for _, present := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/local-app=%v", mode, present), func(t *testing.T) {
				setupEscapedAppTarget(t, mode)
				if !present {
					if err := os.Remove("cmd/admin/main.go"); err != nil {
						t.Fatal(err)
					}
				}
				binding, err := compose.ParseBinding([]byte("project: shop-production\nfiles: [compose.yml]\napps:\n  admin: {service: app, binary: /admin}\n"))
				if err != nil {
					t.Fatal(err)
				}
				for _, name := range []string{"deploy", "use", "deploy:status", "up", "host:provision"} {
					for _, selector := range [][]string{{"admin"}, {"--", "admin"}} {
						for _, rest := range [][]string{{name}, {name, "--help"}, {name, "-h"}, {"help", name}} {
							args := append(slices.Clone(selector), rest...)
							d := selectedDeployment{composeDeployment: composeDeployment{Binding: binding}, target: "production", args: args}
							app, argv, err := d.invocation()
							want := rest
							if rest[0] == "help" && selector[0] != "--" {
								want = []string{name, "--help"}
							}
							if err != nil || app != "admin" || !slices.Equal(argv, want) {
								t.Fatalf("selected App %q: app=%q argv=%q error=%v", args, app, argv, err)
							}
							cmd, handled, err := Dispatch(args, io.Discard)
							if cmd != nil || !handled || err == nil || !strings.Contains(err.Error(), "Confirmation required") || !strings.Contains(err.Error(), `change data in "admin"`) {
								t.Errorf("selected App %q did not reach App consent: handled=%v error=%v", args, handled, err)
							}
						}
					}
				}
			})
		}
	}
}

// TestDeploymentCommandPolicy pins ownership exceptions independently of the shared metadata.
func TestDeploymentCommandPolicy(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, tc := range []struct {
		name                         string
		operation, source, appOwned  bool
		mutates, explicitSourceLocal bool
	}{
		{"up", true, false, true, true, false},
		{"deploy", true, true, true, true, false},
		{"ps", true, false, true, false, false},
		{"logs", true, false, true, false, false},
		{"restart", true, false, true, true, false},
		{"stop", true, false, true, true, false},
		{"start", true, false, true, true, false},
		{"down", true, false, false, true, false},
		{"use", false, true, true, false, false},
		{"host:provision", false, true, true, false, true},
		{"deploy:render", false, true, true, false, true},
		{"deploy:status", false, true, true, false, true},
		{"deploy:settings", false, true, true, false, true},
		{"deploy:listen", false, true, true, false, true},
		{"deploy:ci", false, true, true, false, true},
		{"deploy:rollback", false, true, true, false, true},
		{"deploy:unroute", false, true, true, false, true},
		{"deploy:future", false, true, false, false, true},
		{"build", false, true, false, false, true},
		{"completion", false, true, false, false, false},
		{"__complete", false, true, false, false, false},
		{"about", false, false, false, false, false},
		{"UP", false, false, false, false, false},
		{"", false, false, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := isDeploymentOperation(tc.name); got != tc.operation {
				t.Errorf("operation = %v, want %v", got, tc.operation)
			}
			if got := sourceCommand(tc.name); got != tc.source {
				t.Errorf("source = %v, want %v", got, tc.source)
			}
			if got := AppOwnedCommand(tc.name); got != tc.appOwned {
				t.Errorf("App ownership = %v, want %v", got, tc.appOwned)
			}
			if got := changesStack(tc.name); got != tc.mutates {
				t.Errorf("mutation = %v, want %v", got, tc.mutates)
			}
			if got := explicitSourceName(tc.name); got != tc.explicitSourceLocal {
				t.Errorf("explicit source = %v, want %v", got, tc.explicitSourceLocal)
			}
		})
	}
}
