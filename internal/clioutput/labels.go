package clioutput

import (
	"fmt"
	"strings"

	"goforj.dev/console"
)

// Labels keeps the two-cell command inset and lets Console supply the single separator.
func Labels(marks console.Marks) console.Marks {
	marks = marks.WithLabels()
	for _, label := range []*string{&marks.Action, &marks.Info, &marks.Success, &marks.Warn, &marks.Error, &marks.Debug} {
		*label = "  " + Status(*label)
	}
	return marks
}

// Status aligns the last letter of each label so the message column stays fixed.
func Status(label string) string {
	return fmt.Sprintf("%7s", strings.TrimSpace(label))
}
