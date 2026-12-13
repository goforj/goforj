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
