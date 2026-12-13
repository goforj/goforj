package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestShellCompletion exercises the shipped scripts with real shells and a recording CLI.
func TestShellCompletion(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(dir, "forj"), []byte("#!/bin/sh\n[ \"$1\" = __complete ] || exit 1\nshift\nprintf '<%s>\\n' \"$@\" > words.txt\nprintf '%s\\n' make:command make:controller\n"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, shell, script, invoke, words, want string }{
		{"bash namespace", "bash", bashCompletion, `COMP_WORDBREAKS=:
COMP_LINE='forj admin make:co'
COMP_POINT=${#COMP_LINE}
_forj
printf '%s\n' "${COMPREPLY[@]}"`, "<admin>\n<make:co>", "command\ncontroller"},
		{"bash empty", "bash", bashCompletion, `COMP_LINE='forj '
COMP_POINT=${#COMP_LINE}
_forj
printf '%s\n' "${COMPREPLY[@]}"`, "<>", "make:command\nmake:controller"},
		{"zsh namespace", "zsh", zshCompletion, `words=(forj admin make:co)
CURRENT=3
PREFIX=make:co
_forj`, "<admin>\n<make:co>", "make:command\nmake:controller"},
		{"zsh empty", "zsh", zshCompletion, `words=(forj "")
CURRENT=2
PREFIX=""
_forj`, "<>", "make:command\nmake:controller"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shell, err := exec.LookPath(tc.shell)
			if err != nil {
				t.Skip(err)
			}
			script := tc.script + "\n" + tc.invoke
			if tc.shell == "zsh" {
				script = "compdef(){ :; }\ncompadd(){ shift; print -l -- \"$@\"; }\n" + script
			}
			command := exec.Command(shell, "-f", "-c", script)
			command.Dir = dir
			output, err := command.CombinedOutput()
			if err != nil || strings.TrimSpace(string(output)) != tc.want {
				t.Fatalf("output %q: %v", output, err)
			}
			data, err := os.ReadFile(filepath.Join(dir, "words.txt"))
			if err != nil || strings.TrimSpace(string(data)) != tc.words {
				t.Fatalf("words %q: %v", data, err)
			}
		})
	}
}
