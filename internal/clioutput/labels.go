package clioutput

import (
	"strings"

	"goforj.dev/console"
)

// Inset is the left edge shared by command headings, tables and standalone results.
const Inset = "  "

// Labels aligns stacked messages using the widest label before Console adds its separator.
func Labels(marks console.Marks) console.Marks {
	marks = marks.WithLabels()
	labels := []*string{&marks.Action, &marks.Info, &marks.Success, &marks.Warn, &marks.Error, &marks.Debug}
	width := 0
	for _, label := range labels {
		*label = strings.TrimSpace(*label)
		width = max(width, console.VisibleWidth(*label))
	}
	for _, label := range labels {
		*label = Inset + console.PadLeft(*label, width)
	}
	return marks
}

// ResultLabel anchors a standalone result to the section edge without reserving a status column.
func ResultLabel() string {
	return Inset + strings.TrimSpace(console.DefaultMarks().WithLabels().Success)
}

// Result gives a finished operation the same inset as its surrounding sections.
func Result(message string) {
	console.Println(console.Colorize(console.ColorGreen, ResultLabel()) + " " + message)
}
