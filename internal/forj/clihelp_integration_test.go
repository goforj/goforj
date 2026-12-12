//go:build integration

package forj

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"goforj.dev/internal/testkit"
	"goforj.dev/project"
)

// TestRenderedCLIHelpPreservesRenamedOwnerFormatters proves real App and preboot help retain custom output until migration.
func TestRenderedCLIHelpPreservesRenamedOwnerFormatters(t *testing.T) {
	root := t.TempDir()
	repository, err := testkit.RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	const ownerSource = `package konghelp
import (
	"fmt"
	"io"
	"os"
	"github.com/alecthomas/kong"
	"goforj.dev/clihelp"
)
// FrameworkFormatter preserves the owner's root and selected-command output.
func FrameworkFormatter(options kong.HelpOptions, ctx *kong.Context) error {
	fmt.Fprintln(os.Stdout, "owner formatter")
	return clihelp.FrameworkFormatter(options, ctx)
}
// PrintCommandHelp preserves the owner's standalone preboot output.
func PrintCommandHelp(out io.Writer, node *kong.Node) {
	fmt.Fprintln(out, "owner command")
	clihelp.PrintCommandHelp(out, node)
}
// FirstExampleFromDetail retains parse-error examples.
var FirstExampleFromDetail = clihelp.FirstExampleFromDetail
// CommandParseError retains parse-error wrapping.
var CommandParseError = clihelp.CommandParseError
`
	ownerPath := filepath.Join(root, "internal/konghelp/owner_formatters.go")
	writeProjectRendererTestFile(t, ownerPath, ownerSource)
	// Projects can already use help at package scope in either generated destination.
	writeProjectRendererTestFile(t, filepath.Join(root, "internal/cmd/owner.go"), "package cmd\nfunc help() {}\n")
	writeProjectRendererTestFile(t, filepath.Join(root, "app/worker/wire/owner_test.go"), "package wire\nvar help, helppkg string\n")
	config := project.Config{
		ProjectName: "Owner CLI Help", GoModuleName: "example.com/owner-help",
		Render: project.RenderConfig{Components: project.Components{CLI: true}},
		Apps:   map[string]project.AppConfig{"worker": {Components: project.Components{CLI: true}}},
	}
	testkit.RenderProjectWithForj(t, root, testkit.RenderProjectRequest{Config: config, ModuleReplaces: map[string]string{"goforj.dev": repository}})
	environment := testkit.IntegrationGoProcessEnv(t, map[string]string{"NO_COLOR": "1", "GOWORK": "off"})
	run := func(executable string, args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
		defer cancel()
		command := exec.CommandContext(ctx, executable, args...)
		command.Dir = root
		command.Env = environment
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", executable, args, err, output)
		}
		return string(output)
	}
	for range 2 {
		for _, app := range []string{"app", "worker"} {
			for _, test := range []struct {
				args []string
				want string
			}{
				{args: []string{"--help"}, want: "owner formatter"},
				{args: []string{"make:command", "--help"}, want: "owner command"},
				{args: []string{"hello:world", "--help"}, want: "owner formatter"},
				{args: []string{"about", "--help"}, want: "owner command"},
			} {
				args := append([]string{"run", "./cmd/" + app}, test.args...)
				if output := run("go", args...); !strings.Contains(output, test.want) {
					t.Fatalf("%s %v bypassed local help:\n%s", app, test.args, output)
				}
			}
		}
		got, err := os.ReadFile(ownerPath)
		if err != nil || string(got) != ownerSource {
			t.Fatalf("render changed owner formatter: %v", err)
		}
		run(testkit.EnsureIntegrationForjBinary(t), "render")
	}
	run("go", "test", "./...")
	archive := filepath.Join(t.TempDir(), "konghelp")
	if err := os.Rename(filepath.Dir(ownerPath), archive); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		run(testkit.EnsureIntegrationForjBinary(t), "render")
		for _, app := range []string{"app", "worker"} {
			if output := run("go", "run", "./cmd/"+app, "--help"); strings.Contains(output, "owner formatter") {
				t.Fatalf("%s retained the retired formatter", app)
			}
		}
	}
	run("go", "test", "./...")
}
