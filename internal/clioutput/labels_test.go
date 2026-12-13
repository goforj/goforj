package clioutput

import (
	"bytes"
	"testing"

	"goforj.dev/console"
)

// TestLabels checks the visible message column across streams and continuation lines.
func TestLabels(t *testing.T) {
	var out bytes.Buffer
	marks := Labels(console.ASCIIMarks())
	debug := true
	c := console.New(console.Config{Marks: &marks, Color: console.ColorNever, Stdout: &out, Stderr: &out, DebugEnabled: &debug})
	c.Action("Build")
	c.Info("Checking")
	c.Success("Ready")
	c.Warn("Starting")
	c.Error("Failed\nTry again")
	c.Debug("Retry")
	const want = `      Run Build
     Info Checking
     Done Ready
  Warning Starting
    Error Failed
          Try again
    Debug Retry
`
	if out.String() != want {
		t.Fatalf("unexpected status alignment:\n%s", out.String())
	}
}

// TestResultAlignment keeps standalone completions at the section edge even when labels are active.
func TestResultAlignment(t *testing.T) {
	previous := console.Default()
	t.Cleanup(func() { console.SetDefault(previous) })
	for _, mode := range []console.ColorMode{console.ColorAlways, console.ColorNever} {
		var out bytes.Buffer
		marks := Labels(console.DefaultMarks())
		console.SetDefault(console.New(console.Config{Marks: &marks, Color: mode, Stdout: &out, Stderr: &out}))
		Result("Project initialized")
		console.Warn("Check configuration")
		console.Error("Failed\nTry again")
		const want = "  Done Project initialized\n  Warning Check configuration\n    Error Failed\n          Try again\n"
		if got := console.StripANSI(out.String()); got != want {
			t.Fatalf("message layout = %q, want %q", got, want)
		}
	}
}
