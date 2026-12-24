package makecmd

import (
	"fmt"
	"strings"
	"unicode"

	"goforj.dev/console"
)

// printMakerResult groups one completed operation with its actual files and follow-up commands.
func printMakerResult(action, subject string, details ...console.KeyValue) {
	c := console.Default()
	heading := c.Style(action, console.ColorGreen, console.StyleBold) + "  " + c.Style(subject, console.StyleBold)
	if console.VisibleWidth(heading)+2 > c.Width() {
		heading = c.Wrap(heading, max(1, c.Width()-2))
	}
	c.Printf("%s\n\n%s\n", c.Indent(heading, "  "), makerDetails(c, details))
}

// makerDetail indents the label inside the layout so wrapped values keep their alignment.
func makerDetail(label, value string) console.KeyValue {
	return console.KV("  "+label, value)
}

// makerDetails lets a long generated path use its own line. Soft wrapping keeps
// the path copyable even when it is wider than the terminal.
func makerDetails(c *console.Console, details []console.KeyValue) string {
	if len(details) == 0 || details[0].Key != "  File" {
		return c.RenderKeyValues(details...)
	}
	labelWidth := 0
	for _, row := range details {
		labelWidth = max(labelWidth, console.VisibleWidth(row.Key))
	}
	path := fmt.Sprint(details[0].Value)
	if labelWidth+2+console.VisibleWidth(path) <= c.Width() || strings.IndexFunc(path, unicode.IsControl) >= 0 {
		return c.RenderKeyValues(details...)
	}
	file := "  File\n    " + path
	if len(details) == 1 {
		return file
	}
	return file + "\n" + c.RenderKeyValues(details[1:]...)
}
