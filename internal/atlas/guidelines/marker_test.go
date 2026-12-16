package guidelines

import (
	"strings"
	"testing"
)

// TestUpdateMarkerBlock checks the exact managed text and surrounding user instructions after each edit.
func TestUpdateMarkerBlock(t *testing.T) {
	const start, end = "<!-- goforj-atlas:start -->\n", "<!-- goforj-atlas:end -->\n"
	const oldBlock, newBlock = start + "old\n" + end, start + "new\n" + end
	for _, tc := range []struct {
		name     string
		existing string
		selected bool
		want     string
	}{
		{name: "append", existing: "# Notes\n", selected: true, want: "# Notes\n\n" + newBlock},
		{name: "replace", existing: "before\n\n" + oldBlock + "\nafter\n", selected: true, want: "before\n\n" + newBlock + "\nafter\n"},
		{name: "deduplicate", existing: oldBlock + "\nmiddle\n\n" + start + "dupe\n" + end, selected: true, want: newBlock + "\nmiddle\n"},
		{name: "remove from user instructions", existing: "# Local Rules\n\n" + oldBlock + "\nKeep me.\n", want: "# Local Rules\n\nKeep me.\n"},
		{name: "remove entire file", existing: Block("old") + "\n", want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := UpdateMarkerBlock(tc.existing, "new", tc.selected)
			if err != nil || got != tc.want {
				t.Fatalf("got %q, %v, want %q", got, err, tc.want)
			}
		})
	}
}

// TestUpdateMarkerBlockOwnership protects untouched text, malformed instructions, and Windows checkouts.
func TestUpdateMarkerBlockOwnership(t *testing.T) {
	start, end := "<!-- goforj-atlas:start -->", "<!-- goforj-atlas:end -->"
	for _, content := range []string{start + "\nuser text", end + "\nuser text", start + "\n" + start + "\n" + end} {
		for _, selected := range []bool{true, false} {
			if got, err := UpdateMarkerBlock(content, "new", selected); err == nil || got != content {
				t.Fatalf("malformed markers changed: %q, %v", got, err)
			}
		}
	}
	for _, content := range []string{"  \n\t", "  local rules without newline  ", "Use " + start + " as a marker.\n"} {
		if got, err := UpdateMarkerBlock(content, "", false); err != nil || got != content {
			t.Fatalf("unowned text changed: %q, %v", got, err)
		}
	}
	content := "  user\r\n\r\n" + start + "\r\nold\r\n" + end + "\r\n\r\nend  "
	got, err := UpdateMarkerBlock(content, "new", true)
	if err != nil || got != strings.Replace(content, "old", "new", 1) {
		t.Fatalf("CRLF update: %q, %v", got, err)
	}
}

// TestDiscoveryBlockOwnership keeps Project markers and user edits intact around duplicate rules.
func TestDiscoveryBlockOwnership(t *testing.T) {
	rule, present, err := DiscoveryBlock("", false)
	if err != nil || present || rule == "" {
		t.Fatalf("new rule: present=%t err=%v", present, err)
	}
	prefix := Block("Project instructions") + "\n\n"
	suffix := "\nUser instructions without a final newline"
	existing := prefix + rule + rule + suffix
	for _, remove := range []bool{false, true} {
		got, found, err := DiscoveryBlock(existing, remove)
		want := prefix + rule + suffix
		if remove {
			want = prefix + suffix
		}
		if err != nil || !found || got != want {
			t.Fatalf("remove=%t found=%t err=%v result=%q", remove, found, err, got)
		}
	}
}
