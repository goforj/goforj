package makecmd

import (
	"path/filepath"
	"testing"
)

// TestModelPackageNamesUseCompactLowercaseSegments preserves package naming across the ORM transition.
func TestModelPackageNamesUseCompactLowercaseSegments(t *testing.T) {
	cmd := &ModelCmd{Package: "BillingPortal"}
	if got := cmd.outputDir(); got != filepath.Join("internal", "billingportal") {
		t.Fatalf("model output dir = %q, want internal/billingportal", got)
	}
}
