// Package sqlshape normalizes SQL for stable query fingerprints and bounded diagnostic labels.
package sqlshape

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

// Fingerprint returns the existing eight-character SHA-1 query grouping key, or unknown for blank SQL.
func Fingerprint(sql string) string {
	normalized := normalizeFingerprint(sql)
	if normalized == "" {
		return "unknown"
	}
	sum := sha1.Sum([]byte(normalized))
	return hex.EncodeToString(sum[:4])
}

// normalizeFingerprint redacts SQL literals and collapses lists while preserving the fingerprint contract.
func normalizeFingerprint(sql string) string {
	sql = normalizeDBSQL(sql)
	if sql == "" {
		return ""
	}
	sql = normalizeDBSQLTokens(sql, false)
	sql = dbInListPattern.ReplaceAllStringFunc(sql, func(_ string) string {
		return "IN (?)"
	})
	sql = dbValuesPattern.ReplaceAllStringFunc(sql, func(match string) string {
		upper := strings.ToUpper(match)
		if !strings.HasPrefix(upper, "VALUES") {
			return match
		}
		return "VALUES (?)"
	})
	sql = strings.ToLower(sql)
	sql = strings.Join(strings.Fields(sql), " ")
	return sql
}

// normalizeInspect redacts SQL literals and opaque numeric tokens for diagnostic display.
func normalizeInspect(sql string) string {
	sql = normalizeDBSQL(sql)
	if sql == "" {
		return ""
	}
	sql = normalizeDBSQLTokens(sql, true)
	sql = dbInListPattern.ReplaceAllStringFunc(sql, func(_ string) string {
		return "IN (?)"
	})
	sql = dbValuesPattern.ReplaceAllStringFunc(sql, func(match string) string {
		upper := strings.ToUpper(match)
		if !strings.HasPrefix(upper, "VALUES") {
			return match
		}
		return "VALUES (?)"
	})
	sql = strings.ToLower(sql)
	sql = strings.Join(strings.Fields(sql), " ")
	return sql
}

// normalizeDBSQL collapses whitespace before tokenization.
func normalizeDBSQL(sql string) string {
	sql = strings.Join(strings.Fields(sql), " ")
	if sql == "" {
		return ""
	}
	return sql
}

// normalizeDBSQLTokens keeps SQL structure while replacing literals and parameter names.
func normalizeDBSQLTokens(sql string, inspectMode bool) string {
	tokens := make([]string, 0, len(sql)/4)
	for i := 0; i < len(sql); {
		ch := sql[i]
		switch {
		case isDBWhitespace(ch):
			i++
		case ch == '\'' || ch == '"':
			tokens = append(tokens, "?")
			i = consumeDBQuotedLiteral(sql, i)
		case ch == '`':
			token, next := consumeDBBacktickIdentifier(sql, i)
			if token != "" {
				tokens = append(tokens, token)
			}
			i = next
		case ch == '$' && i+1 < len(sql) && isDBDigit(sql[i+1]):
			tokens = append(tokens, "?")
			i = consumeDBDollarPlaceholder(sql, i)
		case (ch == ':' || ch == '@') && i+1 < len(sql) && isDBIdentStart(sql[i+1]):
			tokens = append(tokens, "?")
			i = consumeDBNamedPlaceholder(sql, i)
		case isDBDigit(ch):
			token, next := consumeDBNumericOrOpaque(sql, i, inspectMode)
			tokens = append(tokens, token)
			i = next
		case isDBIdentStart(ch):
			token, next := consumeDBIdentifier(sql, i)
			tokens = append(tokens, token)
			i = next
		default:
			tokens = append(tokens, string(ch))
			i++
		}
	}
	return compactDBSQLTokens(tokens)
}

// Label returns a redacted query shape bounded to 160 bytes for metric labels.
func Label(sql string) string {
	normalized := normalizeInspect(sql)
	if normalized == "" {
		return "unknown"
	}
	if len(normalized) <= dbMaxQueryShapeLength {
		return normalized
	}
	return strings.TrimSpace(normalized[:dbMaxQueryShapeLength-3]) + "..."
}

// Inspect returns a redacted query shape bounded to 2048 bytes for inspection.
func Inspect(sql string) string {
	normalized := normalizeInspect(sql)
	if normalized == "" {
		return "unknown"
	}
	if len(normalized) <= dbMaxInspectQueryShapeLength {
		return normalized
	}
	return strings.TrimSpace(normalized[:dbMaxInspectQueryShapeLength-3]) + "..."
}

// compactDBSQLTokens keeps punctuation spacing stable so existing hashes remain unchanged.
func compactDBSQLTokens(tokens []string) string {
	if len(tokens) == 0 {
		return ""
	}
	var b strings.Builder
	for _, token := range tokens {
		token = strings.TrimSpace(token)
		if token == "" {
			continue
		}
		switch token {
		case ",", ")", "]":
			trimDBBuilderTrailingSpace(&b)
			b.WriteString(token)
			b.WriteByte(' ')
		case "(":
			if b.Len() > 0 {
				last := b.String()[b.Len()-1]
				if last != ' ' {
					b.WriteByte(' ')
				}
			}
			b.WriteString(token)
		default:
			if b.Len() > 0 {
				last := b.String()[b.Len()-1]
				if last != '(' && last != ' ' {
					b.WriteByte(' ')
				}
			}
			b.WriteString(strings.ToLower(token))
		}
	}
	return strings.TrimSpace(b.String())
}

// trimDBBuilderTrailingSpace removes padding before punctuation without changing token contents.
func trimDBBuilderTrailingSpace(b *strings.Builder) {
	if b.Len() == 0 {
		return
	}
	s := b.String()
	if s[len(s)-1] != ' ' {
		return
	}
	b.Reset()
	b.WriteString(strings.TrimRight(s, " "))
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
	if token == "" {
		return false
	}
	if _, err := strconv.ParseFloat(token, 64); err == nil {
		return true
	}
	return false
}
