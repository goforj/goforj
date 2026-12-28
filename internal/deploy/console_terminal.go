package deploy

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"

	"golang.org/x/term"
)

// errConsoleInterrupt cancels one input line without ending the console session.
var errConsoleInterrupt = errors.New("console input interrupted")

// consoleTerminal retains command history without retaining answers or terminal modes.
type consoleTerminal struct {
	in, out *os.File
	history term.History
}

// newConsoleTerminal keeps ownership of the supplied terminal files with the caller.
func newConsoleTerminal(in, out *os.File) *consoleTerminal {
	return &consoleTerminal{in: in, out: out}
}

// readLine restores cooked input before the caller runs commands or asks another question.
func (t *consoleTerminal) readLine(prompt string, complete func(string, int, rune) (string, int, bool)) (line string, err error) {
	if t.in.Fd() == ^uintptr(0) {
		return "", io.EOF
	}
	state, err := term.MakeRaw(int(t.in.Fd()))
	if err != nil {
		return "", err
	}
	defer func() {
		err = errors.Join(err, flushConsoleInput(t.in), term.Restore(int(t.in.Fd()), state))
	}()
	// Input queued for an earlier prompt must never answer a later confirmation.
	if err := flushConsoleInput(t.in); err != nil {
		return "", err
	}
	rw := &consoleLineIO{in: bufio.NewReader(t.in), out: t.out}
	editor := term.NewTerminal(rw, prompt)
	editor.AutoCompleteCallback = complete
	if complete != nil {
		if t.history != nil {
			editor.History = t.history
		}
		t.history = editor.History
	}
	if width, height, sizeErr := term.GetSize(int(t.out.Fd())); sizeErr == nil && width > 0 && height > 0 {
		if err := editor.SetSize(width, height); err != nil {
			return "", err
		}
	}
	editor.SetBracketedPasteMode(true)
	defer func() {
		editor.SetBracketedPasteMode(false)
		err = errors.Join(err, rw.writeErr)
	}()
	if rw.writeErr != nil {
		return "", rw.writeErr
	}
	line, err = editor.ReadLine()
	if errors.Is(err, errConsoleInterrupt) || errors.Is(err, io.EOF) {
		_, _ = rw.Write([]byte("\r\n"))
	}
	if err != nil {
		return "", err
	}
	return line, nil
}

// consoleLineIO filters input before x/term maps Ctrl+C to the same error as Ctrl+D.
type consoleLineIO struct {
	in       *bufio.Reader
	out      io.Writer
	pending  []byte
	writeErr error
}

// Read withholds whole bracketed pastes so pasted newlines cannot submit commands or answers.
func (r *consoleLineIO) Read(p []byte) (int, error) {
	if r.writeErr != nil {
		return 0, r.writeErr
	}
	if len(p) == 0 {
		return 0, nil
	}
	if len(r.pending) == 0 {
		b, err := r.readByte()
		if err != nil {
			return 0, err
		}
		if b == 3 {
			return 0, errConsoleInterrupt
		}
		if b == 4 {
			return 0, io.EOF
		}
		r.pending = []byte{b}
		if b == '\x1b' {
			if err := r.readEscape(); err != nil {
				return 0, err
			}
		}
	}
	n := copy(p, r.pending)
	r.pending = r.pending[n:]
	return n, nil
}

// readByte treats a closed input file as the end of the console session.
func (r *consoleLineIO) readByte() (byte, error) {
	b, err := r.in.ReadByte()
	if errors.Is(err, os.ErrClosed) {
		err = io.EOF
	}
	return b, err
}

// readEscape distinguishes paste markers without waiting for extra bytes after arrow keys.
func (r *consoleLineIO) readEscape() error {
	const start = "\x1b[200~"
	for len(r.pending) < len(start) {
		b, err := r.readByte()
		if err != nil {
			return err
		}
		if b == 3 {
			return errConsoleInterrupt
		}
		if b == 4 {
			return io.EOF
		}
		r.pending = append(r.pending, b)
		if b != start[len(r.pending)-1] {
			return nil
		}
	}
	return r.readPaste()
}

// readPaste bounds retained input while consuming rejected pastes through their closing marker.
func (r *consoleLineIO) readPaste() error {
	const end = "\x1b[201~"
	const limit = 64 * 1024
	var tail [len(end)]byte
	rejected := false
	for {
		b, err := r.readByte()
		if err != nil {
			return err
		}
		copy(tail[:], tail[1:])
		tail[len(tail)-1] = b
		if len(r.pending) < limit {
			r.pending = append(r.pending, b)
		} else {
			rejected = true
		}
		if b == '\r' || b == '\n' || b == 3 || b == 4 {
			rejected = true
		}
		if bytes.Equal(tail[:], []byte(end)) {
			if rejected {
				r.pending = nil
				return errConsoleInterrupt
			}
			return nil
		}
	}
}

// Write records errors because x/term does not propagate every prompt or redraw failure.
func (r *consoleLineIO) Write(p []byte) (int, error) {
	n, err := r.out.Write(p)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	if r.writeErr == nil {
		r.writeErr = err
	}
	return n, err
}
