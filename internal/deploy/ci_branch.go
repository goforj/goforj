package deploy

import (
	"fmt"
	"regexp"
	"strings"
)

// workflowBranchFilter preserves Actions ordering so later positive patterns can re-include a branch.
func workflowBranchFilter(value any, branch string, ignore bool) (bool, error) {
	patterns, ok := value.([]any)
	if !ok || len(patterns) == 0 {
		return false, fmt.Errorf("push branch filter requires a nonempty list of patterns")
	}
	matched, positive := false, false
	for _, item := range patterns {
		pattern, ok := item.(string)
		if !ok || pattern == "" {
			return false, fmt.Errorf("push branch filter requires nonempty string patterns")
		}
		negative := strings.HasPrefix(pattern, "!")
		if negative {
			if ignore {
				return false, fmt.Errorf("branches-ignore cannot use negative pattern %q; use branches instead", pattern)
			}
			pattern = strings.TrimPrefix(pattern, "!")
		} else {
			positive = true
		}
		re, err := workflowBranchPattern(pattern)
		if err != nil {
			return false, err
		}
		if re.MatchString(branch) {
			matched = !negative
		}
	}
	if !positive {
		return false, fmt.Errorf("push branches requires at least one positive pattern")
	}
	if ignore {
		return !matched, nil
	}
	return matched, nil
}

// workflowBranchPattern follows Actions filters, whose ? and + quantify the preceding character.
func workflowBranchPattern(pattern string) (*regexp.Regexp, error) {
	// Actions syntax differs from path.Match and keeps * from crossing a branch's slash.
	if pattern == "" {
		return nil, fmt.Errorf("cannot inspect an empty branch pattern")
	}
	var expression strings.Builder
	expression.Grow(len(pattern) + 2)
	expression.WriteByte('^')
	quantifiable := false
	runes := []rune(pattern)
	for i := 0; i < len(runes); i++ {
		switch c := runes[i]; c {
		case '\\':
			i++
			if i == len(runes) {
				return nil, fmt.Errorf("cannot inspect branch pattern %q: trailing escape", pattern)
			}
			expression.WriteString(regexp.QuoteMeta(string(runes[i])))
			quantifiable = true
		case '*':
			atom := "[^/]*"
			if i+1 < len(runes) && runes[i+1] == '*' {
				i++
				atom = ".*"
				if i+1 < len(runes) && runes[i+1] == '/' {
					i++
					atom = "(?:.*/)?"
				}
			}
			expression.WriteString(atom)
			quantifiable = false
		case '?', '+':
			if !quantifiable {
				return nil, fmt.Errorf("cannot inspect branch pattern %q: unsupported quantifier", pattern)
			}
			expression.WriteRune(c)
			quantifiable = false
		case '[':
			end := i + 1
			for end < len(runes) && runes[end] != ']' {
				c := runes[end]
				if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
					return nil, fmt.Errorf("cannot inspect branch pattern %q: unsupported character class", pattern)
				}
				end++
			}
			if end == len(runes) || end == i+1 {
				return nil, fmt.Errorf("cannot inspect branch pattern %q: malformed character class", pattern)
			}
			expression.WriteString(string(runes[i : end+1]))
			i = end
			quantifiable = true
		case '(', ')', '{', '}':
			return nil, fmt.Errorf("cannot inspect branch pattern %q: unsupported pattern syntax", pattern)
		default:
			expression.WriteString(regexp.QuoteMeta(string(c)))
			quantifiable = true
		}
	}
	expression.WriteByte('$')
	re, err := regexp.Compile(expression.String())
	if err != nil {
		return nil, fmt.Errorf("cannot inspect branch pattern %q: %w", pattern, err)
	}
	return re, nil
}
