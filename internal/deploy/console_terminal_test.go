//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package deploy

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
	"golang.org/x/term"
)

// terminalResult carries a completed prompt across the PTY test boundary.
type terminalResult struct {
	line string
	err  error
}

// terminalHarness synchronizes input with prompts rather than terminal scheduling delays.
type terminalHarness struct {
	t       *testing.T
	master  *os.File
	slave   *os.File
	console *consoleTerminal
	output  chan []byte
	pending []byte
	state   *term.State
}

// newTerminalHarness uses a real PTY so raw-mode transitions and kernel input queues are exercised.
func newTerminalHarness(t *testing.T) *terminalHarness {
	t.Helper()
	master, slave, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	state, err := term.GetState(int(slave.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	h := monitorTerminal(t, master)
	h.slave, h.state, h.console = slave, state, newConsoleTerminal(slave, slave)
	t.Cleanup(func() { _ = slave.Close() })
	return h
}

// monitorTerminal collects PTY output for both the line editor and full console subprocess.
func monitorTerminal(t *testing.T, master *os.File) *terminalHarness {
	t.Helper()
	h := &terminalHarness{t: t, master: master, output: make(chan []byte, 128)}
	done := make(chan struct{})
	t.Cleanup(func() { close(done); _ = master.Close() })
	go func() {
		defer close(h.output)
		buf := make([]byte, 4096)
		for {
			n, err := master.Read(buf)
			if n > 0 {
				select {
				case h.output <- bytes.Clone(buf[:n]):
				case <-done:
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	return h
}

// awaitOutput waits until the editor has displayed the requested prompt or edit.
func (h *terminalHarness) awaitOutput(want string) {
	h.t.Helper()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		if at := bytes.Index(h.pending, []byte(want)); at >= 0 {
			h.pending = h.pending[at+len(want):]
			return
		}
		select {
		case p, ok := <-h.output:
			if !ok {
				h.t.Fatalf("terminal closed while waiting for %q: %q", want, h.pending)
			}
			h.pending = append(h.pending, p...)
		case <-timer.C:
			h.t.Fatalf("timed out waiting for %q: %q", want, h.pending)
		}
	}
}

// prompt starts an editor read and waits until the terminal is ready for fresh input.
func (h *terminalHarness) prompt(complete func(string, int, rune) (string, int, bool)) <-chan terminalResult {
	h.t.Helper()
	result := make(chan terminalResult, 1)
	go func() {
		line, err := h.console.readLine("test> ", complete)
		result <- terminalResult{line, err}
	}()
	h.awaitOutput("test> ")
	return result
}

// send writes keystrokes through the terminal's master side.
func (h *terminalHarness) send(input string) {
	h.t.Helper()
	if _, err := io.WriteString(h.master, input); err != nil {
		h.t.Fatal(err)
	}
}

// result checks both the logical result and restoration of the terminal's original mode.
func (h *terminalHarness) result(result <-chan terminalResult, line string, wantErr error) {
	h.t.Helper()
	select {
	case got := <-result:
		if got.line != line || !errors.Is(got.err, wantErr) {
			h.t.Fatalf("readLine = (%q, %v), want (%q, %v)", got.line, got.err, line, wantErr)
		}
	case <-time.After(3 * time.Second):
		h.t.Fatal("readLine did not finish")
	}
	state, err := term.GetState(int(h.slave.Fd()))
	if err != nil {
		h.t.Fatal(err)
	}
	if !reflect.DeepEqual(state, h.state) {
		h.t.Fatal("terminal mode was not restored")
	}
}

// noCompletion keeps command history enabled without replacing ordinary editing keys.
func noCompletion(line string, pos int, key rune) (string, int, bool) {
	return line, pos, false
}

// TestConsoleProjectConfirmation requires the full Compose name even with a short prompt.
func TestConsoleProjectConfirmation(t *testing.T) {
	h := newTerminalHarness(t)
	s := consoleSession{target: "production", host: "ops@host", terminal: h.console}
	s.saved, s.Project = true, "shop-production"
	for _, tc := range []struct {
		answer string
		want   error
	}{
		{"shop", errConsoleInterrupt},
		{"shop-production", nil},
	} {
		done := make(chan terminalResult, 1)
		go func() { done <- terminalResult{err: s.confirm("", []string{"down"})} }()
		h.awaitOutput("Type shop-production to continue:")
		h.send(tc.answer + "\r")
		h.result(done, "", tc.want)
	}
}

// TestConsoleTerminalEditing checks editing and completion over an actual terminal.
func TestConsoleTerminalEditing(t *testing.T) {
	h := newTerminalHarness(t)
	result := h.prompt(noCompletion)
	h.send("abc\x1b[D\x7fZ\r")
	h.result(result, "aZc", nil)
	result = h.prompt(func(line string, pos int, key rune) (string, int, bool) {
		if key == '\t' {
			return "help", 4, true
		}
		return line, pos, false
	})
	h.send("he\t\r")
	h.result(result, "help", nil)
}

// TestConsoleTerminalHistory isolates confirmation answers from session command history.
func TestConsoleTerminalHistory(t *testing.T) {
	h := newTerminalHarness(t)
	result := h.prompt(noCompletion)
	h.send("status\r")
	h.result(result, "status", nil)
	result = h.prompt(noCompletion)
	h.send("other\r")
	h.result(result, "other", nil)
	result = h.prompt(noCompletion)
	h.send("\x1b[A\x1b[A\x1b[B\r")
	h.result(result, "other", nil)
	result = h.prompt(nil)
	h.send("\x1b[A\r")
	h.result(result, "", nil)
	result = h.prompt(nil)
	h.send("yes\r")
	h.result(result, "yes", nil)
	result = h.prompt(noCompletion)
	h.send("\x1b[A\r")
	h.result(result, "other", nil)
	other := newTerminalHarness(t)
	result = other.prompt(noCompletion)
	other.send("\x1b[A\r")
	other.result(result, "", nil)
}

// TestConsoleTerminalInterruptAndEOF distinguishes cancellation from session termination.
func TestConsoleTerminalInterruptAndEOF(t *testing.T) {
	h := newTerminalHarness(t)
	result := h.prompt(noCompletion)
	h.send("partial\x03")
	h.result(result, "", errConsoleInterrupt)
	result = h.prompt(noCompletion)
	h.send("ok\r")
	h.result(result, "ok", nil)
	result = h.prompt(noCompletion)
	h.send("partial\x04")
	h.result(result, "", io.EOF)
}

// TestConsoleTerminalClosedInput ends the session when its input file is already closed.
func TestConsoleTerminalClosedInput(t *testing.T) {
	h := newTerminalHarness(t)
	_ = h.slave.Close()
	if _, err := h.console.readLine("test> ", noCompletion); !errors.Is(err, io.EOF) {
		t.Fatalf("closed input error = %v, want EOF", err)
	}
}

// TestConsoleTerminalPaste rejects pasted newlines and requires a fresh Enter for single-line pastes.
func TestConsoleTerminalPaste(t *testing.T) {
	for _, confirm := range []bool{false, true} {
		t.Run(map[bool]string{false: "command", true: "confirmation"}[confirm], func(t *testing.T) {
			h := newTerminalHarness(t)
			complete := noCompletion
			if confirm {
				complete = nil
			}
			result := h.prompt(complete)
			h.send("\x1b[200~deploy\nyes\r\x1b[201~yes\r")
			h.result(result, "", errConsoleInterrupt)
			result = h.prompt(complete)
			h.send("\x1b[200~yes\x1b[201~")
			h.awaitOutput("yes")
			select {
			case got := <-result:
				t.Fatalf("paste submitted without Enter: %+v", got)
			default:
			}
			h.send("\r")
			h.result(result, "yes", nil)
		})
	}
}

// TestConsoleTerminalQueuedAnswer discards typeahead before entering a confirmation.
func TestConsoleTerminalQueuedAnswer(t *testing.T) {
	h := newTerminalHarness(t)
	result := h.prompt(noCompletion)
	h.send("deploy\ryes\r")
	h.result(result, "deploy", nil)
	h.send("yes\n")
	result = h.prompt(nil)
	h.send("no\r")
	h.result(result, "no", nil)
}

// TestConsoleTerminalOutputFailure restores terminal modes even when its output disappears.
func TestConsoleTerminalOutputFailure(t *testing.T) {
	h := newTerminalHarness(t)
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	_ = writer.Close()
	h.console.out = writer
	if _, err := h.console.readLine("test> ", noCompletion); err == nil {
		t.Fatal("closed output was accepted")
	}
	state, err := term.GetState(int(h.slave.Fd()))
	if err != nil || !reflect.DeepEqual(state, h.state) {
		t.Fatalf("terminal not restored after output failure: %v", err)
	}
}

// TestConsoleInputPasteBoundaries checks fragmented markers and bounded rejection without terminal timing.
func TestConsoleInputPasteBoundaries(t *testing.T) {
	for _, input := range []string{
		"\x1b[200~first\nsecond\x1b[201~",
		"\x1b[200~" + strings.Repeat("x", 65536) + "\x1b[201~",
		"\x1b[200~first\x03second\x1b[201~",
	} {
		r := &consoleLineIO{in: bufio.NewReaderSize(strings.NewReader(input), 16), out: io.Discard}
		if _, err := io.ReadAll(r); !errors.Is(err, errConsoleInterrupt) {
			t.Fatalf("Read paste error = %v, want interrupt", err)
		}
	}
	r := &consoleLineIO{in: bufio.NewReader(strings.NewReader("\x1b[200~unfinished")), out: io.Discard}
	if _, err := r.Read(make([]byte, 256)); !errors.Is(err, io.EOF) {
		t.Fatalf("unterminated paste error = %v, want EOF", err)
	}
}
