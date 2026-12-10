package schema

import (
	"fmt"
	"slices"
	"strings"
)

// constraintDefinition retains the declared key order or check expression until compilation.
type constraintDefinition struct {
	columns, referenced []string
	parent, expression  string
	notValid            bool
}

// ConstraintChange configures a named foreign key or CHECK added to an existing table.
type ConstraintChange struct {
	definition *constraintDefinition
}

// NotValid skips the initial scan of existing rows while enforcing the constraint on new writes.
// PostgreSQL only. Use ValidateConstraint in a later migration after repairing any historical violations.
func (c ConstraintChange) NotValid() { c.definition.notValid = true }

// AddForeignKey adds a named foreign key on PostgreSQL, MySQL, and MariaDB.
// Pair local and referenced columns in key order. On SQLite, add the foreign key when creating or rebuilding the table.
// On PostgreSQL, call NotValid to defer checking existing rows.
func (s *Editor) AddForeignKey(table, name string, columns []string, parent string, referenced []string) ConstraintChange {
	def := &constraintDefinition{columns: slices.Clone(columns), parent: parent, referenced: slices.Clone(referenced)}
	s.steps = append(s.steps, operation{kind: "foreignKey", table: table, name: name, constraint: def})
	return ConstraintChange{def}
}

// AddCheck adds a named CHECK on PostgreSQL, MySQL, and MariaDB. Supply a trusted SQL
// predicate valid for the target engine. On SQLite, define the check when creating or rebuilding the table.
// On PostgreSQL, call NotValid to defer checking existing rows.
func (s *Editor) AddCheck(table, name, expression string) ConstraintChange {
	def := &constraintDefinition{expression: expression}
	s.steps = append(s.steps, operation{kind: "check", table: table, name: name, constraint: def})
	return ConstraintChange{def}
}

// ValidateConstraint checks existing rows against a named foreign key or CHECK. PostgreSQL only.
// Run it in a later migration so the transaction that added the constraint has released its table lock.
func (s *Editor) ValidateConstraint(table, name string) {
	s.steps = append(s.steps, operation{kind: "validateConstraint", table: table, name: name})
}

// DropConstraint removes a named constraint on PostgreSQL, MySQL, and MariaDB.
// On SQLite, rebuild the table with the intended constraints.
func (s *Editor) DropConstraint(table, name string) {
	s.steps = append(s.steps, operation{kind: "dropConstraint", table: table, name: name})
}

// renderConstraint keeps unsupported validation modes from silently changing enforcement.
func (s *Editor) renderConstraint(op operation, table, name string) (string, error) {
	if op.kind == "validateConstraint" {
		if s.dialect != "postgres" {
			return "", fmt.Errorf("ValidateConstraint requires PostgreSQL")
		}
		return "ALTER TABLE " + table + " VALIDATE CONSTRAINT " + name, nil
	}
	def := op.constraint
	if def != nil && def.notValid && s.dialect != "postgres" {
		return "", fmt.Errorf("NotValid requires PostgreSQL")
	}
	if s.dialect == "sqlite" {
		return "", fmt.Errorf("rebuild the SQLite table to change named constraints")
	}
	if op.kind == "dropConstraint" {
		return "ALTER TABLE " + table + " DROP CONSTRAINT " + name, nil
	}
	sql := "ALTER TABLE " + table + " ADD CONSTRAINT " + name
	if op.kind == "check" {
		if strings.TrimSpace(def.expression) == "" || strings.ContainsRune(def.expression, 0) {
			return "", fmt.Errorf("invalid CHECK expression on %s", name)
		}
		sql += " CHECK (" + def.expression + ")"
	} else {
		if !identifier.MatchString(def.parent) {
			return "", fmt.Errorf("invalid referenced table %q", def.parent)
		}
		if len(def.columns) == 0 || len(def.columns) != len(def.referenced) {
			return "", fmt.Errorf("foreign key %s needs matching local and referenced columns", name)
		}
		local, err := s.constraintColumns(def.columns)
		if err != nil {
			return "", err
		}
		parent, err := s.constraintColumns(def.referenced)
		if err != nil {
			return "", err
		}
		sql += " FOREIGN KEY (" + local + ") REFERENCES " + s.quote(def.parent) + " (" + parent + ")"
	}
	if def.notValid {
		sql += " NOT VALID"
	}
	return sql, nil
}

// constraintColumns preserves composite key order and quotes each identifier independently.
func (s *Editor) constraintColumns(columns []string) (string, error) {
	names := make([]string, len(columns))
	for i, column := range columns {
		if !identifier.MatchString(column) {
			return "", fmt.Errorf("invalid foreign key column %q", column)
		}
		names[i] = s.quote(column)
	}
	return strings.Join(names, ", "), nil
}
