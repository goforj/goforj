package deploy

import (
	"errors"
	"strings"
	"unicode"
)

// consoleArgs treats quotes as argument boundaries without evaluating shell syntax.
// Reject redirects and command chains before asking for approval of just the first command.
func consoleArgs(line string) ([]string, error) {
	var args []string
	var word strings.Builder
	var quote rune
	var escaped, started bool
	flush := func() {
		if started {
			args = append(args, word.String())
			word.Reset()
			started = false
		}
	}
	for _, r := range line {
		switch {
		case escaped:
			if quote == '"' && !strings.ContainsRune("\"\\$`", r) {
				word.WriteByte('\\')
			}
			word.WriteRune(r)
			escaped = false
		case r == '\\' && quote != '\'':
			escaped = true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				word.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote = r
		case unicode.IsSpace(r):
			flush()
			continue
		case strings.ContainsRune("|&;<>`()", r):
			return nil, errors.New("run one command at a time. Quote shell operators to pass them as arguments")
		default:
			word.WriteRune(r)
		}
		started = true
	}
	if escaped || quote != 0 {
		return nil, errors.New("unfinished quote or escape")
	}
	flush()
	if len(args) > 0 && args[0] == "forj" {
		args = args[1:]
	}
	return args, nil
}
