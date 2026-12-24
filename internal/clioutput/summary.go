package clioutput

import (
	"strings"
	"time"

	"goforj.dev/console"
)

// Pair aligns short terminal results without splitting paths or URLs. Reserved
// cells belong to a status mark printed by the caller. Logs keep their separator.
func Pair(c *console.Console, label, separator, value string, reserved int) string {
	if !c.IsInteractive() || strings.ContainsAny(label+value, "\r\n\t") {
		return label + separator + value
	}
	// Limit the distance between related values on wide displays.
	available := c.Width()
	width := min(available, 80) - reserved
	if console.VisibleWidth(label)+console.VisibleWidth(value)+5 > width {
		return label + separator + value
	}
	if width != available {
		color := console.ColorNever
		if c.SupportsColor() {
			color = console.ColorAlways
		}
		c = console.New(console.Config{Width: width, Color: color})
	}
	return c.Summary().Row(label, value).Dotted().Render()
}

// Elapsed keeps short operations visible without implying precision beyond milliseconds.
func Elapsed(elapsed time.Duration) string {
	if elapsed > 0 && elapsed < time.Millisecond {
		return "<1ms"
	}
	if elapsed < time.Second {
		return elapsed.Round(time.Millisecond).String()
	}
	return elapsed.Round(100 * time.Millisecond).String()
}
