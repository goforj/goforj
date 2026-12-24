package clioutput

import (
	"strings"
	"testing"
	"time"

	"goforj.dev/console"
)

// TestPair keeps status marks inside the available width and preserves plain log text.
func TestPair(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		width       int
		reserved    int
		interactive bool
		color       console.ColorMode
		wantWidth   int
	}{
		{"plain log", 80, 0, false, console.ColorNever, 0},
		{"narrow", 16, 3, true, console.ColorNever, 0},
		{"normal", 48, 0, true, console.ColorNever, 48},
		{"colored", 62, 4, true, console.ColorAlways, 58},
		{"wide", 180, 0, true, console.ColorNever, 80},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := console.New(console.Config{
				Width:              tc.width,
				Color:              tc.color,
				InteractiveEnabled: &tc.interactive,
			})
			label := c.Style("Build 世界", console.StyleBold)
			got := Pair(c, label, " in ", "42ms", tc.reserved)
			if tc.wantWidth == 0 {
				if got != label+" in 42ms" {
					t.Fatal(got)
				}
				return
			}
			plain := console.StripANSI(got)
			if console.VisibleWidth(got) != tc.wantWidth || !strings.HasPrefix(plain, "Build 世界 ...") || !strings.HasSuffix(plain, " 42ms") {
				t.Fatalf("unexpected result %q", got)
			}
			if strings.Contains(got, console.ColorGray) != (tc.color == console.ColorAlways) {
				t.Fatalf("wrong dot color %q", got)
			}
			if got := Pair(c, "Logs", ": ", "a\nb", 0); got != "Logs: a\nb" {
				t.Fatal(got)
			}
		})
	}
}

// TestElapsed checks timing boundaries for builds, renders and dev milestones.
func TestElapsed(t *testing.T) {
	t.Parallel()
	for elapsed, want := range map[time.Duration]string{
		0:                       "0s",
		time.Microsecond:        "<1ms",
		time.Millisecond:        "1ms",
		120 * time.Millisecond:  "120ms",
		1270 * time.Millisecond: "1.3s",
	} {
		if got := Elapsed(elapsed); got != want {
			t.Errorf("Elapsed(%v) = %q, want %q", elapsed, got, want)
		}
	}
}
