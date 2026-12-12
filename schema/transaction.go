package schema

import "strings"

// controlsTransaction identifies standalone commands that replace or end the runner's
// transaction. Savepoints stay within it, as do transaction keywords inside a trigger body.
func controlsTransaction(statement, dialect string) bool {
	if dialect != "postgres" && dialect != "sqlite" {
		return false
	}
	nestedComments := dialect == "postgres"
	word, rest := sqlKeyword(statement, nestedComments)
	switch word {
	case "BEGIN", "COMMIT", "END", "ABORT":
		return true
	case "ROLLBACK":
		next, rest := sqlKeyword(rest, nestedComments)
		if next == "TRANSACTION" || next == "WORK" {
			next, _ = sqlKeyword(rest, nestedComments)
		}
		return next != "TO"
	case "START", "PREPARE":
		next, _ := sqlKeyword(rest, nestedComments)
		return next == "TRANSACTION"
	}
	return false
}

// sqlKeyword reads one leading keyword without interpreting quoted SQL or procedural bodies.
func sqlKeyword(sql string, nestedComments bool) (string, string) {
	for {
		sql = strings.TrimLeft(sql, " \t\r\n\v\f;\uFEFF")
		switch {
		case strings.HasPrefix(sql, "--"):
			endings := "\n"
			if nestedComments {
				endings = "\r\n"
			}
			end := strings.IndexAny(sql, endings)
			if end < 0 {
				return "", ""
			}
			sql = sql[end+1:]
		case strings.HasPrefix(sql, "/*"):
			sql = afterBlockComment(sql[2:], nestedComments)
		default:
			end := 0
			for end < len(sql) {
				c := sql[end]
				if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
					break
				}
				end++
			}
			return strings.ToUpper(sql[:end]), sql[end:]
		}
	}
}

// afterBlockComment consumes a SQL block comment using the driver's nesting rule.
func afterBlockComment(sql string, nested bool) string {
	depth := 1
	for len(sql) > 0 {
		switch {
		case strings.HasPrefix(sql, "*/"):
			sql = sql[2:]
			depth--
			if depth == 0 {
				return sql
			}
		case nested && strings.HasPrefix(sql, "/*"):
			sql = sql[2:]
			depth++
		default:
			sql = sql[1:]
		}
	}
	return ""
}
