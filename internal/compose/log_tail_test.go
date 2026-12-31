package compose

import "testing"

// TestValidLogTail keeps the same limits for local and managed log commands.
func TestValidLogTail(t *testing.T) {
	for _, value := range []string{"0", "01", DefaultLogTail, "all", "18446744073709551615"} {
		if !ValidLogTail(value) {
			t.Errorf("rejected log tail %q", value)
		}
	}
	for _, value := range []string{"", "-1", "+1", "1.5", " 1", "1 ", "ALL", "18446744073709551616"} {
		if ValidLogTail(value) {
			t.Errorf("accepted log tail %q", value)
		}
	}
}
