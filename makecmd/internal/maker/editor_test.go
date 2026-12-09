package maker

import "testing"

// TestGeneratedFileOpeningRequiresOptIn verifies the default, environment modes, and flag overrides.
func TestGeneratedFileOpeningRequiresOptIn(t *testing.T) {
	tests := []struct {
		name        string
		mode        string
		open        bool
		noOpen      bool
		interactive bool
		ci          bool
		wantOpen    bool
		invalidMode string
	}{
		{name: "unset in interactive terminal", interactive: true},
		{name: "never in interactive terminal", mode: "never", interactive: true},
		{name: "invalid mode in interactive terminal", mode: "typo", interactive: true, invalidMode: "typo"},
		{name: "auto in interactive terminal", mode: "auto", interactive: true, wantOpen: true},
		{name: "auto outside terminal", mode: "auto"},
		{name: "auto in CI", mode: "auto", interactive: true, ci: true},
		{name: "always in CI", mode: "always", ci: true, wantOpen: true},
		{name: "open overrides never", mode: "never", open: true, wantOpen: true},
		{name: "no-open overrides always", mode: "always", noOpen: true, interactive: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			decision, invalidMode := generatedFileOpenDecisionFor(tt.open, tt.noOpen, tt.mode, tt.interactive, tt.ci)
			if decision.open != tt.wantOpen || invalidMode != tt.invalidMode {
				t.Fatalf("open = %v, invalid mode = %q, want open = %v and invalid mode = %q", decision.open, invalidMode, tt.wantOpen, tt.invalidMode)
			}
		})
	}
}
