// Package fingerprint groups SQL statements for database metrics and inspection.
// Diagnostic shapes may contain SQL comments and PostgreSQL dollar-quoted text.
package fingerprint

import (
	"crypto/sha1"
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

var (
	dbInListPattern    = regexp.MustCompile(`(?i)\bIN\s*\((?:\s*\?\s*,)*\s*\?\s*\)`)
	dbValuesPattern    = regexp.MustCompile(`(?i)\bVALUES\s*\((?:[^()]|\([^()]*\))*\)`)
	dbHexBlobPattern   = regexp.MustCompile(`\b[0-9a-f]{24,}\b`)
	dbLongTokenPattern = regexp.MustCompile(`\b[a-z0-9_]{32,}\b`)
)

const (
	dbMaxQueryShapeLength        = 160
	dbMaxInspectQueryShapeLength = 2048
)

// SQL returns an eight-character SHA-1 grouping key for a query, or "unknown" for blank SQL.
func SQL(sql string) string {
	normalized := normalize(sql, false)
	if normalized == "" {
		return "unknown"
	}
	sum := sha1.Sum([]byte(normalized))
	return hex.EncodeToString(sum[:4])
}

// normalize collapses SQL lists after tokenization. Diagnostic output also redacts opaque numeric tokens.
func normalize(sql string, inspectMode bool) string {
	sql = strings.Join(strings.Fields(sql), " ")
	sql = redactTokens(sql, inspectMode)
	sql = dbInListPattern.ReplaceAllString(sql, "in (?)")
	sql = dbValuesPattern.ReplaceAllString(sql, "values (?)")
	return strings.Join(strings.Fields(sql), " ")
}

// redactTokens preserves the spacing and case used to derive existing query IDs.
func redactTokens(sql string, inspectMode bool) string {
	var b strings.Builder
	for i := 0; i < len(sql); {
		ch := sql[i]
		var token string
		switch {
		case isDBWhitespace(ch):
			i++
			continue
		case ch == '\'' || ch == '"':
			token = "?"
			i = consumeDBQuotedLiteral(sql, i)
		case ch == '`':
			token, i = consumeDBBacktickIdentifier(sql, i)
		case ch == '$' && i+1 < len(sql) && isDBDigit(sql[i+1]):
			token = "?"
			i = consumeDBDollarPlaceholder(sql, i)
		case (ch == ':' || ch == '@') && i+1 < len(sql) && isDBIdentStart(sql[i+1]):
			token = "?"
			i = consumeDBNamedPlaceholder(sql, i)
		case isDBDigit(ch):
			token, i = consumeDBNumericOrOpaque(sql, i, inspectMode)
		case isDBIdentStart(ch):
			token, i = consumeDBIdentifier(sql, i)
		default:
			token = string(ch)
			i++
		}

		switch token {
		case ",", ")", "]":
			// Closing punctuation attaches to the previous token.
		default:
			if b.Len() > 0 && (token == "(" || b.String()[b.Len()-1] != '(') {
				b.WriteByte(' ')
			}
		}
		b.WriteString(strings.ToLower(token))
	}
	return b.String()
}

// Label returns a redacted query shape bounded to 160 bytes for metric labels.
func Label(sql string) string {
	return diagnosticLabel(sql, dbMaxQueryShapeLength)
}

// Inspect returns a redacted query shape bounded to 2048 bytes for inspection.
func Inspect(sql string) string {
	return diagnosticLabel(sql, dbMaxInspectQueryShapeLength)
}

// diagnosticLabel uses the same redaction for metrics and inspection, with separate byte limits.
func diagnosticLabel(sql string, limit int) string {
	shape := normalize(sql, true)
	if shape == "" {
		return "unknown"
	}
	if len(shape) <= limit {
		return shape
	}
	return strings.TrimSpace(shape[:limit-3]) + "..."
}

// isDBWhitespace recognizes whitespace while scanning SQL bytes.
func isDBWhitespace(ch byte) bool {
	return unicode.IsSpace(rune(ch))
}

// isDBDigit recognizes decimal digits in literals and positional parameters.
func isDBDigit(ch byte) bool {
	return ch >= '0' && ch <= '9'
}

// isDBIdentStart recognizes the identifier prefix supported by the query tokenizer.
func isDBIdentStart(ch byte) bool {
	return ch == '_' || (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z')
}

// isDBIdentPart keeps qualified names and dollar suffixes within identifier tokens.
func isDBIdentPart(ch byte) bool {
	return isDBIdentStart(ch) || isDBDigit(ch) || ch == '.' || ch == '$'
}

// isDBOpaquePart keeps UUID-like values intact for diagnostic redaction.
func isDBOpaquePart(ch byte) bool {
	return isDBIdentPart(ch) || ch == '-'
}

// consumeDBQuotedLiteral skips escaped and doubled quotes so literal contents stay redacted.
func consumeDBQuotedLiteral(sql string, start int) int {
	quote := sql[start]
	i := start + 1
	for i < len(sql) {
		if sql[i] == quote {
			if quote == '\'' && i+1 < len(sql) && sql[i+1] == '\'' {
				i += 2
				continue
			}
			return i + 1
		}
		if sql[i] == '\\' && i+1 < len(sql) {
			i += 2
			continue
		}
		i++
	}
	return len(sql)
}

// consumeDBBacktickIdentifier preserves quoted identifiers in normalized shapes.
func consumeDBBacktickIdentifier(sql string, start int) (string, int) {
	i := start + 1
	for i < len(sql) && sql[i] != '`' {
		i++
	}
	if i >= len(sql) {
		return strings.ToLower(strings.TrimSpace(sql[start:])), len(sql)
	}
	return strings.ToLower(sql[start : i+1]), i + 1
}

// consumeDBDollarPlaceholder collapses positional parameter indices into one placeholder.
func consumeDBDollarPlaceholder(sql string, start int) int {
	i := start + 1
	for i < len(sql) && isDBDigit(sql[i]) {
		i++
	}
	return i
}

// consumeDBNamedPlaceholder collapses named parameters independently of their spelling.
func consumeDBNamedPlaceholder(sql string, start int) int {
	i := start + 1
	for i < len(sql) && (isDBIdentStart(sql[i]) || isDBDigit(sql[i])) {
		i++
	}
	return i
}

// consumeDBNumericOrOpaque preserves fingerprint compatibility while redacting opaque diagnostic tokens.
func consumeDBNumericOrOpaque(sql string, start int, inspectMode bool) (string, int) {
	i := start
	hasAlphaOrDash := false
	for i < len(sql) && isDBOpaquePart(sql[i]) {
		if (sql[i] >= 'a' && sql[i] <= 'z') || (sql[i] >= 'A' && sql[i] <= 'Z') || sql[i] == '-' || sql[i] == '_' {
			hasAlphaOrDash = true
		}
		i++
	}
	token := sql[start:i]
	if inspectMode && hasAlphaOrDash {
		return "?", i
	}
	if isDBNumericLiteral(token) {
		return "?", i
	}
	return strings.ToLower(token), i
}

// consumeDBIdentifier redacts long opaque tokens without hiding ordinary identifiers.
func consumeDBIdentifier(sql string, start int) (string, int) {
	i := start
	for i < len(sql) && isDBIdentPart(sql[i]) {
		i++
	}
	token := strings.ToLower(sql[start:i])
	if dbHexBlobPattern.MatchString(token) || dbLongTokenPattern.MatchString(token) {
		return "?", i
	}
	return token, i
}

// isDBNumericLiteral uses floating-point syntax to recognize supported numeric literals.
func isDBNumericLiteral(token string) bool {
	_, err := strconv.ParseFloat(token, 64)
	return err == nil
}
