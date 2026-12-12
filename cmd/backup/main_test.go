package main

import (
	"strings"
	"testing"
)

// TestInvalidRequest ensures malformed input fails before a backup operation can touch disk.
func TestInvalidRequest(t *testing.T) {
	for _, tc := range []struct{ operation, request, want string }{
		{"unknown", "{}", "unknown backup operation"},
		{"restore", "{", "unexpected EOF"},
		{"prune", `{"unexpected":true}`, "unknown field"},
	} {
		err := run(tc.operation, strings.NewReader(tc.request))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: expected %q, got %v", tc.operation, tc.want, err)
		}
	}
}
