package cli

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"goforj.dev/command"
	"goforj.dev/internal/cmd"
	"goforj.dev/internal/deploy"
)

// TestFrameworkCommandOwnershipParity requires every registered command and alias to have deliberate preboot ownership.
func TestFrameworkCommandOwnershipParity(t *testing.T) {
	t.Chdir(t.TempDir())
	// A runtime classification must fail here, before any external process could run.
	t.Setenv("FORJ_CONFIG_DIR", "relative-invalid-directory")
	root := &cmd.RootCmd{}
	app := command.New("goforj")
	app.Root(&root.RootCmd)
	app.Add(root.CommandList()...)
	model, err := app.Describe()
	if err != nil {
		t.Fatal(err)
	}
	runtime := []string{"up", "down", "ps", "logs", "start", "stop", "restart", "hello:world"}
	var names []string
	for _, node := range model.Commands {
		switch {
		case node.Name != "hello:world" && slices.Contains(runtime, node.Name):
			if node.Group != "services" {
				t.Errorf("service command %q is listed under %q", node.Name, node.Group)
			}
		case deploy.AppOwnedCommand(node.Name):
			if node.Group != "deploy" && !strings.HasPrefix(node.Name, "deploy:") {
				t.Errorf("deployment command %q is listed under %q", node.Name, node.Group)
			}
		case node.Group == "deploy" || strings.HasPrefix(node.Name, "deploy:"):
			t.Errorf("registered deployment command %q has no preboot App ownership rule", node.Name)
		}
		names = append(names, node.Name)
		names = append(names, node.Aliases...)
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			for _, args := range [][]string{{name}, {name, "--help"}, {"help", name}} {
				cmd, handled, err := deploy.Dispatch(args, io.Discard)
				if slices.Contains(runtime, name) {
					if cmd != nil || !handled || err == nil {
						t.Errorf("runtime command %q bypassed target lookup: cmd=%v, handled=%v, error=%v", args, cmd, handled, err)
					}
				} else if cmd != nil || handled || err != nil {
					t.Errorf("registered local command %q reached target lookup: cmd=%v, handled=%v, error=%v", args, cmd, handled, err)
				}
			}
		})
	}
}

// TestScopedBackupHelpStaysReadOnly verifies framework parsing needs neither an App build nor local environment creation.
func TestScopedBackupHelpStaysReadOnly(t *testing.T) {
	t.Chdir(t.TempDir())
	writeGeneratedAppMarker(t)
	writeSourceApp(t, "admin")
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
	for _, args := range [][]string{
		{"admin", "backup:plan", "--help"},
		{"help", "admin", "backup:plan"},
		{"admin", "help", "backup:plan"},
	} {
		args = normalizeHelp(args, true)
		name, rest, ok := resolveAppPrefix(args, true)
		if !ok || name != "admin" || !shouldRunFrameworkCommandWithAppEnv(rest) {
			t.Fatalf("scoped backup ownership lost for %q: app=%q, args=%q", args, name, rest)
		}
		if printSourceHelp(args) {
			t.Fatalf("scoped framework help was intercepted as App source help: %q", args)
		}
		var out strings.Builder
		app.Streams(nil, &out, &out)
		if err := app.Run(t.Context(), rest); err != nil {
			t.Fatalf("framework backup help %q: %v", rest, err)
		}
		if !strings.Contains(out.String(), "backup:plan") {
			t.Fatalf("missing framework backup help: %s", out.String())
		}
		if err := initializeParsedEnvironment(rest, root, true); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{".env", "bin", "logs"} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("backup help created local state %s: %v", path, err)
		}
	}
}

// deploymentCommandNames lists every framework command introduced with deployment support.
func deploymentCommandNames() []string {
	return []string{"up", "ps", "logs", "start", "stop", "restart", "use", "deploy", "host:provision",
		"deploy:render", "deploy:status", "deploy:settings", "deploy:listen", "deploy:ci", "deploy:rollback", "deploy:unroute"}
}

// TestScopedDeploymentSourceOwnership keeps help and completion on the selected App's command grammar.
func TestScopedDeploymentSourceOwnership(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("FORJ_CONFIG_DIR", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	writeSourceApp(t, "admin")
	writeDiscoveryFile(t, "go.mod", "module example.com/shop\n")
	var source strings.Builder
	source.WriteString("package admin\nimport \"goforj.dev/command\"\ntype RootCmd struct {\n")
	for i := range deploymentCommandNames() {
		fmt.Fprintf(&source, "Command%d Command%d `cmd:\"\"`\n", i, i)
	}
	source.WriteString("}\n")
	for i, name := range deploymentCommandNames() {
		fmt.Fprintf(&source, "type Command%d struct { AppOnly bool `help:\"App-owned flag\"` }\n// Signature identifies the App command.\nfunc (*Command%d) Signature() string { return `name:\"%s\" help:\"App-owned command\"` }\n", i, i, name)
	}
	writeDiscoveryFile(t, "app/admin/root.go", source.String())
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
	for _, name := range deploymentCommandNames() {
		for _, selector := range [][]string{{"admin"}, {"--", "admin"}} {
			for _, rest := range [][]string{{name, "--help"}, {name, "-h"}, {"help", name}} {
				args := normalizeHelp(append(slices.Clone(selector), rest...), true)
				selected, remaining, ok := resolveAppPrefix(args, true)
				if !ok || selected != "admin" || !scopedAppCommand(remaining) {
					t.Fatalf("App source ownership lost for %q", args)
				}
				out := captureStdout(t, func() {
					if !printSourceHelp(args) {
						t.Errorf("App source help not handled for %q", args)
					}
				})
				if !strings.Contains(out, "--app-only") {
					t.Errorf("App help used framework grammar for %q: %s", args, out)
				}
			}
			words := append(slices.Clone(selector), name, "--app-")
			if got := completions(&model, words, true); !slices.Equal(got, []string{"--app-only"}) {
				t.Errorf("App completion %q = %q", words, got)
			}
		}
	}
	for _, name := range []string{"build", "down", "backup:plan"} {
		if scopedAppCommand([]string{name}) {
			t.Errorf("established framework command %s changed ownership", name)
		}
	}
}

// TestScopedDeploymentBinaryOwnership exercises the real CLI with an App binary and no source tree.
func TestScopedDeploymentBinaryOwnership(t *testing.T) {
	if args := os.Getenv("FORJ_TEST_SCOPED_DEPLOYMENT_ARGS"); args != "" {
		os.Args = append([]string{"forj"}, strings.Split(args, "\n")...)
		Run()
		os.Exit(0)
	}
	if runtime.GOOS == "windows" {
		t.Skip("POSIX App binary fixture")
	}
	t.Chdir(t.TempDir())
	t.Setenv("CI", "")
	t.Setenv("FORJ_CONFIG_DIR", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	writeDiscoveryFile(t, "bin/admin", "#!/bin/sh\nprintf 'app:%s\\n' \"$@\"\n")
	if err := os.Chmod("bin/admin", 0700); err != nil {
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
	for _, name := range deploymentCommandNames() {
		for _, selector := range [][]string{{"admin"}, {"--", "admin"}} {
			if got := completions(&model, append(slices.Clone(selector), name, "--"), false); len(got) != 0 {
				t.Errorf("binary-only App %s inherited framework completion: %q", name, got)
			}
			for _, rest := range [][]string{{name}, {name, "--help"}, {"help", name}} {
				args := append(slices.Clone(selector), rest...)
				child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestScopedDeploymentBinaryOwnership$")
				child.Dir, _ = filepath.Abs(".")
				child.Env = append(os.Environ(), "FORJ_TEST_SCOPED_DEPLOYMENT_ARGS="+strings.Join(args, "\n"))
				out, err := child.CombinedOutput()
				wantArgs := rest
				if rest[0] == "help" {
					wantArgs = []string{name, "--help"}
				}
				want := "app:" + strings.Join(wantArgs, "\napp:") + "\n"
				if err != nil || string(out) != want {
					t.Fatalf("App binary %q: output=%q, want=%q, error=%v", args, out, want, err)
				}
			}
		}
	}
}
