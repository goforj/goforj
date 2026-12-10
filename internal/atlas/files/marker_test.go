package files

import (
	"strings"
	"testing"
)

func TestMergeMarkerBlockAppendsWhenMissing(t *testing.T) {
	got, err := UpdateMarkerBlock("# Notes\n", DefaultMarker, "generated", true)
	want := "# Notes\n\n<!-- goforj-atlas:start -->\ngenerated\n<!-- goforj-atlas:end -->\n"
	if err != nil || got != want {
		t.Fatalf("unexpected merge:\n%s", got)
	}
}

func TestMergeMarkerBlockReplacesExisting(t *testing.T) {
	existing := "before\n\n<!-- goforj-atlas:start -->\nold\n<!-- goforj-atlas:end -->\n\nafter\n"
	got, err := UpdateMarkerBlock(existing, DefaultMarker, "new", true)
	want := "before\n\n<!-- goforj-atlas:start -->\nnew\n<!-- goforj-atlas:end -->\n\nafter\n"
	if err != nil || got != want {
		t.Fatalf("unexpected merge:\n%s", got)
	}
}

func TestMergeMarkerBlockRemovesDuplicates(t *testing.T) {
	existing := "<!-- goforj-atlas:start -->\nold\n<!-- goforj-atlas:end -->\n\nmiddle\n\n<!-- goforj-atlas:start -->\ndupe\n<!-- goforj-atlas:end -->\n"
	got, err := UpdateMarkerBlock(existing, DefaultMarker, "new", true)
	want := "<!-- goforj-atlas:start -->\nnew\n<!-- goforj-atlas:end -->\n\nmiddle\n"
	if err != nil || got != want {
		t.Fatalf("unexpected merge:\n%s", got)
	}
}

func TestRemoveMarkerBlockPreservesUserContent(t *testing.T) {
	existing := "# Local Rules\n\n<!-- goforj-atlas:start -->\nold\n<!-- goforj-atlas:end -->\n\nKeep me.\n"
	got, err := UpdateMarkerBlock(existing, DefaultMarker, "", false)
	if err != nil || got != "# Local Rules\n\nKeep me.\n" {
		t.Fatalf("unexpected content after marker removal: %q", got)
	}
}

func TestRemoveMarkerBlockReturnsEmptyForGeneratedOnlyFile(t *testing.T) {
	existing := Block(DefaultMarker, "generated") + "\n"
	if got, err := UpdateMarkerBlock(existing, DefaultMarker, "", false); err != nil || got != "" {
		t.Fatalf("expected empty content, got %q", got)
	}
}

// TestUpdateMarkerBlockOwnership protects untouched text, malformed instructions, and Windows checkouts.
func TestUpdateMarkerBlockOwnership(t *testing.T) {
	start, end := "<!-- goforj-atlas:start -->", "<!-- goforj-atlas:end -->"
	for _, content := range []string{start + "\nuser text", end + "\nuser text", start + "\n" + start + "\n" + end} {
		for _, selected := range []bool{true, false} {
			if got, err := UpdateMarkerBlock(content, DefaultMarker, "new", selected); err == nil || got != content {
				t.Fatalf("malformed markers changed: %q, %v", got, err)
			}
		}
	}
	for _, content := range []string{"  \n\t", "  local rules without newline  ", "Use " + start + " as a marker.\n"} {
		if got, err := UpdateMarkerBlock(content, DefaultMarker, "", false); err != nil || got != content {
			t.Fatalf("unowned text changed: %q, %v", got, err)
		}
	}
	content := "  user\r\n\r\n" + start + "\r\nold\r\n" + end + "\r\n\r\nend  "
	got, err := UpdateMarkerBlock(content, DefaultMarker, "new", true)
	if err != nil || got != strings.Replace(content, "old", "new", 1) {
		t.Fatalf("CRLF update: %q, %v", got, err)
	}
}
