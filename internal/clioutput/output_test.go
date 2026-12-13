package clioutput

import (
	"errors"
	"testing"
)

// TestCommandError checks that launcher suggestions never replace more specific parser guidance.
func TestCommandError(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ command, message, names, want string }{
		{"buid", "unknown command \"buid\"", "build,dev", "Unknown command \"buid\"\nDid you mean \"build\"?"},
		{"buid", "unknown command \"buid\", did you mean \"build\"?", "", "Unknown command \"buid\"\nDid you mean \"build\"?"},
		{"buid", "unexpected argument buid", "build,dev", "Unknown command \"buid\"\nDid you mean \"build\"?"},
		{"buid", "unexpected argument buid, did you mean \"build\"?", "", "Unknown command \"buid\"\nDid you mean \"build\"?"},
		{"bu", "unexpected argument bu", "buy,bug", "Unknown command \"bu\""},
		{"uil", "unexpected argument uil", "build,xxxz", "Unknown command \"uil\""},
		{"dev", "unexpected argument value", "", "unexpected argument value"},
		{"dev", "unknown flag --bad", "", "unknown flag --bad"},
		{"a", "unexpected argument a\nmore", "", "unexpected argument a\nmore"},
		{"", "unexpected argument ", "", "unexpected argument "},
	} {
		cause := errors.New(test.message)
		got := CommandError(test.command, cause, test.names)
		if !errors.Is(got, cause) || got.Error() != test.want {
			t.Errorf("%q: got %q, want %q with original cause", test.message, got, test.want)
		}
	}
}
