//go:build !windows

package terminalinput

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
	"goforj.dev/console"
	"golang.org/x/term"
)

// TestContextPromptChild exercises cancellation inside a real terminal prompt.
func TestContextPromptChild(t *testing.T) {
	if os.Getenv("GOFORJ_TERMINALINPUT_CHILD") != "1" {
		return
	}
	interactive := true
	console.SetDefault(console.New(console.Config{
		Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, InteractiveEnabled: &interactive,
	}))

	before, err := term.GetState(int(os.Stdin.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := signalContext()
	defer stop()
	terminal, cleanup, err := WithContext(ctx, console.Default())
	if err != nil {
		t.Fatal(err)
	}
	var promptErr error
	switch os.Getenv("GOFORJ_TERMINALINPUT_MODE") {
	case "line":
		_, promptErr = terminal.AskRequired("Username")
	case "secret":
		_, promptErr = terminal.AskSecret("Password")
	default:
		t.Fatal("missing prompt mode")
	}
	cleanupErr := cleanup()
	after, stateErr := term.GetState(int(os.Stdin.Fd()))
	if !errors.Is(promptErr, context.Canceled) {
		t.Fatalf("prompt error = %v, want context cancellation", promptErr)
	}
	if cleanupErr != nil || stateErr != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("terminal state was not restored: cleanup=%v state=%v", cleanupErr, stateErr)
	}
	_, _ = io.WriteString(os.Stdout, "PROMPT_CANCELLED_AND_TERMINAL_RESTORED\n")
}

// signalContext cancels terminal prompts when the test sends SIGTERM to its child.
func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), syscall.SIGTERM)
}

// TestWithContextCancellationRestoresTerminal verifies both line and secret reads are cancellable.
func TestWithContextCancellationRestoresTerminal(t *testing.T) {
	for _, mode := range []string{"line", "secret"} {
		t.Run(mode, func(t *testing.T) {
			command := exec.Command(os.Args[0], "-test.run=^TestContextPromptChild$")
			command.Env = append(os.Environ(), "GOFORJ_TERMINALINPUT_CHILD=1", "GOFORJ_TERMINALINPUT_MODE="+mode)
			terminal, err := pty.Start(command)
			if err != nil {
				t.Fatal(err)
			}
			defer terminal.Close()
			wait := make(chan error, 1)
			go func() { wait <- command.Wait() }()
			waited := false
			defer func() {
				if !waited {
					_ = command.Process.Kill()
					<-wait
				}
			}()

			type readResult struct {
				data []byte
				err  error
			}
			reads := make(chan readResult, 1)
			go func() {
				buffer := make([]byte, 128)
				for {
					n, readErr := terminal.Read(buffer)
					if n > 0 || readErr != nil {
						reads <- readResult{data: append([]byte(nil), buffer[:n]...), err: readErr}
					}
					if readErr != nil {
						return
					}
				}
			}()
			var output bytes.Buffer
			promptDeadline := time.After(5 * time.Second)
			for !strings.Contains(output.String(), ": ") {
				select {
				case read := <-reads:
					output.Write(read.data)
					if read.err != nil {
						t.Fatalf("terminal closed before prompt: %v\n%s", read.err, output.String())
					}
				case <-promptDeadline:
					t.Fatal("prompt did not start")
				}
			}
			if err := command.Process.Signal(syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-wait:
				waited = true
				for {
					select {
					case read := <-reads:
						output.Write(read.data)
						if read.err != nil {
							goto drained
						}
					case <-time.After(time.Second):
						goto drained
					}
				}
			drained:
				if err != nil {
					t.Fatalf("child prompt process: %v\n%s", err, output.String())
				}
			case <-time.After(5 * time.Second):
				_ = command.Process.Kill()
				t.Fatalf("prompt did not stop after cancellation\n%s", output.String())
			}
			if !strings.Contains(output.String(), "PROMPT_CANCELLED_AND_TERMINAL_RESTORED") {
				t.Fatalf("child did not report successful restoration: %s", output.String())
			}
		})
	}
}
