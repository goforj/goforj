package build

import (
	"strings"
	"testing"
	"time"
)

// TestTerminalTiming separates human-readable stage names from the redirected timing protocol.
func TestTerminalTiming(t *testing.T) {
	t.Parallel()
	for stage, label := range map[string]string{"generate": "Generate", "wire": "Wire", "go build": "Compile", "build:api-index": "API index", "custom": "custom"} {
		got := terminalTiming(stage, 12*time.Millisecond, " cached ")
		if !strings.HasPrefix(got, "  "+label) || !strings.HasSuffix(got, "    12ms  cached") {
			t.Errorf("%s: %q", stage, got)
		}
	}
	if got := terminalTiming("build:api-index", time.Second, "app app, unchanged, 0 diagnostics"); !strings.HasSuffix(got, "  unchanged, 0 diagnostics") {
		t.Error(got)
	}
	if got := terminalTiming("build:api-index", time.Second, "app billing, unchanged"); !strings.HasSuffix(got, "  app billing, unchanged") {
		t.Error(got)
	}
	if got := terminalTiming("Total", time.Second, ""); got != "  Total                   1s" {
		t.Errorf("total: %q", got)
	}
}
