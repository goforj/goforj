//go:build integration && !windows

package cli

import (
	"bufio"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
)

// TestInteractiveCompletion checks what the shell inserts after Tab, including Bash's colon splitting.
func TestInteractiveCompletion(t *testing.T) {
	tools := t.TempDir()
	binary := filepath.Join(tools, "forj")
	build := exec.Command("go", "build", "-o", binary, "../cmd/forj")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	t.Chdir(t.TempDir())
	writeSourceApp(t, "app")
	writeSourceApp(t, "billing")
	writeDiscoveryFile(t, "go.mod", "module example.org/ledger\n")
	writeDiscoveryFile(t, ".goforj.yml", "project_name: Ledger\n")

	writeDiscoveryFile(t, "app/billing/root.go", `package billing

type RootCmd struct{ Invoice InvoiceCmd }
func (r *RootCmd) CommandList() []command.Definition {
    return []command.Definition{&r.Invoice}
}

type InvoiceCmd struct{ DryRun bool; Format string }
func (c *InvoiceCmd) Define(cmd *command.Command) {
    cmd.Name("invoice:send").Summary("Send invoice")
    cmd.Flag(&c.DryRun)
    cmd.Flag(&c.Format).In("csv", "json")
}
`)
	// A broken sibling must never force a build or hide the healthy App.
	writeDiscoveryFile(t, "app/root.go", "package app\ntype RootCmd struct{ Missing missing.Cmd `cmd:\"\"` }")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--help"}, "invoice:send"},
		{[]string{"help", "billing", "invoice:send"}, "--dry-run"},
		{[]string{"__complete", "billing", "invoice:"}, "invoice:send"},
	} {
		command := exec.Command(binary, tc.args...)
		command.Env = []string{"PATH=" + tools, "HOME=" + tools, "NO_COLOR=1"}
		out, err := command.CombinedOutput()
		if err != nil || !strings.Contains(string(out), tc.want) {
			t.Fatalf("without Go, %q: %v, %s", tc.args, err, out)
		}
		if tc.args[0] == "--help" && !strings.Contains(string(out), "go run ./cmd/app --help") {
			t.Fatalf("missing partial discovery diagnostic: %s", out)
		}
	}
	for _, shell := range []string{"bash", "zsh"} {
		t.Run(shell, func(t *testing.T) {
			path, err := exec.LookPath(shell)
			if err != nil {
				if os.Getenv("CI") != "" {
					t.Fatal(err)
				}
				t.Skip(err)
			}
			args := []string{"--noprofile", "--norc", "-i"}
			// Bash 3.2 on macOS can silently skip scripts sourced through process substitution.
			setup := `set -o emacs
source /dev/stdin <<< "$(forj completion bash)"`
			if shell == "zsh" {
				args = []string{"-f", "-i"}
				setup = `autoload -Uz compinit && compinit -u -D && bindkey -e
source <(forj completion zsh)`
			}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, path, args...)
			cmd.Env = []string{"PATH=" + tools + ":/bin:/usr/bin", "TERM=xterm-256color", "HOME=" + t.TempDir(), "HISTFILE=/dev/null", "INPUTRC=/dev/null", "LC_ALL=C"}
			terminal, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 24, Cols: 120})
			if err != nil {
				t.Fatal(err)
			}
			defer terminal.Close()
			// The shell function records the accepted line. Completion calls command forj directly.
			reader := bufio.NewReader(terminal)
			send := func(line string) {
				t.Helper()
				if _, err := io.WriteString(terminal, line); err != nil {
					t.Fatal(err)
				}
			}
			await := func(want string) {
				t.Helper()
				var output strings.Builder
				for !strings.HasSuffix(output.String(), want) {
					b, err := reader.ReadByte()
					if err != nil {
						t.Fatalf("waiting for %q: %v, output %q", want, err, output.String())
					}
					output.WriteByte(b)
				}
			}
			send(setup + "\nforj() { printf 'ACCEPTED[%s]\\n' \"$*\"; }\nPS1=READY''OK\n")
			await("READYOK")
			for _, tc := range []struct{ input, want string }{
				{"dow", "down"},
				{"billing invoice:send --format j", "billing invoice:send --format json"},
				{"billing invoice:send --format=c", "billing invoice:send --format=csv"},
				{"build --timi", "build --timings"},
				{"bill", "billing"},
				{"billing invoice:se", "billing invoice:send"},
				{"billing invoice:send --dry", "billing invoice:send --dry-run"},
			} {
				send("forj " + tc.input + "\t")
				await(tc.want)
				send("\n")
				await("ACCEPTED[" + tc.want + "]")
				await("READYOK")
			}
			send("exit 0\n")
			_, _ = io.Copy(io.Discard, terminal)
			if err := cmd.Wait(); err != nil {
				t.Fatal(err)
			}
		})
	}
	for _, name := range []string{".env", "bin"} {
		if _, err := os.Stat(name); !os.IsNotExist(err) {
			t.Errorf("unexpected side effect %s: %v", name, err)
		}
	}
}
