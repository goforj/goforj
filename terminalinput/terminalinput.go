// Package terminalinput builds context-aware Console prompts for real terminals.
package terminalinput

import (
	"context"
	"errors"
	"io"
	"os"

	"github.com/muesli/cancelreader"
	"goforj.dev/console"
	"golang.org/x/term"
)

// WithContext returns a Console whose terminal reads stop when ctx is canceled.
// Injected Consoles remain untouched when stdin is not a terminal.
func WithContext(ctx context.Context, fallback *console.Console) (*console.Console, func() error, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	stdin := os.Stdin
	if !fallback.IsInteractive() || !term.IsTerminal(int(stdin.Fd())) {
		return fallback, func() error { return nil }, nil
	}

	reader, err := cancelreader.NewReader(stdin)
	if err != nil {
		return nil, nil, err
	}
	interactive := true
	contextualReader := contextReader{ctx: ctx, reader: reader}
	terminal := console.New(console.Config{
		Stdin:              contextualReader,
		Stdout:             os.Stdout,
		Stderr:             os.Stderr,
		InteractiveEnabled: &interactive,
		ReadSecret: func() (string, error) {
			return readSecret(ctx, contextualReader)
		},
	})

	callbackDone := make(chan struct{})
	stopCancellation := context.AfterFunc(ctx, func() {
		reader.Cancel()
		close(callbackDone)
	})
	cleanup := func() error {
		if !stopCancellation() {
			<-callbackDone
		}
		return reader.Close()
	}
	return terminal, cleanup, nil
}

// contextReader replaces canceled terminal reads with the caller's context error.
type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

// Read returns context cancellation after the underlying terminal read is unblocked.
func (r contextReader) Read(data []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.reader.Read(data)
	if contextErr := r.ctx.Err(); contextErr != nil {
		return n, contextErr
	}
	return n, err
}

// readSecret uses raw terminal input so cancellation can interrupt the hidden read.
func readSecret(ctx context.Context, reader io.Reader) (secret string, err error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	fd := int(os.Stdin.Fd())
	state, err := term.MakeRaw(fd)
	if err != nil {
		return "", err
	}
	defer func() {
		err = errors.Join(err, term.Restore(fd, state))
	}()

	terminal := term.NewTerminal(terminalReadWriter{Reader: reader, Writer: os.Stdout}, "")
	secret, err = terminal.ReadPassword("")
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return secret, err
}

// terminalReadWriter combines the cancelable input reader with standard terminal output.
type terminalReadWriter struct {
	io.Reader
	io.Writer
}
