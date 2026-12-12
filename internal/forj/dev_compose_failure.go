package forj

import (
	"fmt"
	"regexp"
	"strings"
)

// composePortConflict matches Docker's endpoint diagnostic without exposing its internal network ID.
var composePortConflict = regexp.MustCompile(` on endpoint (\S+) \([[:xdigit:]]+\): Bind for (\S+) failed: port is already allocated$`)

// composeProgress identifies Compose's animated counters, spinner frames and completed rows.
var composeProgress = regexp.MustCompile(`^(?:\[\+\]\s|[✔⠁-⣿]\s|(?:Container|Network|Volume)\s+\S+\s+(?:Creating|Created|Starting|Started|Running|Waiting|Healthy)$)`)

// devComposeFailure omits live redraws from the final report while retaining unfamiliar diagnostics.
func devComposeFailure(reason, output string) error {
	lines := strings.Split(output, "\n")
	details := lines[:0]
	for _, line := range lines {
		if composeProgress.MatchString(line) {
			continue
		}
		if match := composePortConflict.FindStringSubmatch(line); match != nil {
			line = fmt.Sprintf("%s could not bind to %s because the port is already in use.", match[1], match[2])
		}
		details = append(details, line)
	}
	if detail := strings.TrimSpace(strings.Join(details, "\n")); detail != "" {
		return fmt.Errorf("Docker Compose %s\n\n%s", reason, detail)
	}
	return fmt.Errorf("Docker Compose %s", reason)
}
