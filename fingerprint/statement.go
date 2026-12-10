package fingerprint

import "strings"

// Statement returns the operation and target telemetry labels for SQL.
// It preserves the keyword-prefix and first-keyword heuristics used by generated database loggers.
func Statement(sql string) (operation, target string) {
	fields := strings.Fields(sql)
	if len(fields) == 0 {
		return "other", "unknown"
	}
	head := strings.ToUpper(fields[0])
	var keyword string
	switch {
	case strings.HasPrefix(head, "SELECT"), strings.HasPrefix(head, "WITH"):
		operation, keyword = "query", "FROM"
	case strings.HasPrefix(head, "INSERT"), strings.HasPrefix(head, "REPLACE"):
		operation, keyword = "create", "INTO"
	case strings.HasPrefix(head, "UPDATE"):
		operation, keyword = "update", "UPDATE"
	case strings.HasPrefix(head, "DELETE"):
		operation, keyword = "delete", "FROM"
	case strings.HasPrefix(head, "PRAGMA"):
		operation, keyword = "query", "PRAGMA"
	case strings.HasPrefix(head, "SHOW"), strings.HasPrefix(head, "DESCRIBE"), strings.HasPrefix(head, "EXPLAIN"):
		if len(fields) > 1 {
			return "query", statementIdentifier(fields[1])
		}
		return "query", "other"
	default:
		return "other", "other"
	}

	for i, field := range fields {
		if strings.ToUpper(field) != keyword {
			continue
		}
		if i+1 < len(fields) {
			if target := statementIdentifier(fields[i+1]); target != "" {
				return operation, target
			}
		}
		break
	}
	return operation, "other"
}

// statementIdentifier preserves the punctuation cleanup applied to a single SQL field in database telemetry.
func statementIdentifier(field string) string {
	field = strings.Trim(field, "`\"'()")
	field = strings.TrimSuffix(field, ";")
	field = strings.TrimSuffix(field, ",")
	field = strings.TrimPrefix(field, ".")
	if index := strings.IndexByte(field, '('); index >= 0 {
		field = field[:index]
	}
	if index := strings.IndexByte(field, '.'); index >= 0 {
		field = field[index+1:]
	}
	return strings.ToLower(strings.TrimSpace(strings.Trim(field, "`\"'()")))
}
