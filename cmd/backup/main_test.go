package main

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"goforj.dev/internal/backupcli"
)

// TestInvalidRequest ensures malformed input fails before a backup operation can touch disk.
func TestInvalidRequest(t *testing.T) {
	t.Setenv("APP_BACKUP_DRIVER", "local")
	for _, tc := range []struct{ operation, request, want string }{
		{"unknown", "{}", "unknown backup operation"},
		{"restore", "{", "unexpected EOF"},
		{"prune", `{"unexpected":true}`, "unknown field"},
		{"prune", "null", "complete prune"},
		{"prune", `{"Path":"missing","DryRun":true}`, "complete prune"},
		{"prune", `{"Path":"missing","Keep":0}`, "complete prune"},
		{"prune", `{"Path":"missing","Keep":0,"DryRun":true} {}`, "complete prune"},
		{"prune", `{"Path":"missing","Keep":0,"DryRun":true,"DryRun":false}`, "complete prune"},
	} {
		err := run(tc.operation, strings.NewReader(tc.request))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: expected %q, got %v", tc.operation, tc.want, err)
		}
	}
}

// TestExplicitPruneOptions keeps an intentional zero retention distinct from an omitted field.
func TestExplicitPruneOptions(t *testing.T) {
	t.Setenv("APP_BACKUP_DRIVER", "local")
	body, err := json.Marshal(backupcli.PruneCmd{Path: t.TempDir(), Keep: 0, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := run("prune", bytes.NewReader(body)); err != nil {
		t.Fatal(err)
	}
}

// TestInterruptedRequest prevents dispatch when the CLI pipe fails.
func TestInterruptedRequest(t *testing.T) {
	if err := run("create", iotest.ErrReader(io.ErrClosedPipe)); err != io.ErrClosedPipe {
		t.Fatalf("unexpected read error: %v", err)
	}
}
