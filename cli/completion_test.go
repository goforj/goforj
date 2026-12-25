package cli

import (
	"slices"
	"testing"

	"goforj.dev/command"
	"goforj.dev/internal/cmd"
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
	if got := completions(&model, []string{"--en"}, true); !slices.Contains(got, "--env") {
		t.Fatalf("missing environment selector: %q", got)
	}
	for _, invalid := range []string{"", "a b", "cmd\nnext", "$(echo bad)", "a\x1b[0m"} {
		if validCandidate(invalid) {
			t.Errorf("unsafe completion %q", invalid)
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
