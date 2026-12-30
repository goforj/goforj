package cli

import (
	"io"
	"os"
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
