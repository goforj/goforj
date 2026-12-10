// Package schema describes GoForj migrations and renders them for the selected database.
package schema

import (
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Migration groups both directions under one application-owned type.
type Migration interface {
	// Up describes the forward changes.
	Up(*Editor)
	// Down describes the rollback.
	Down(*Editor)
}

// DialectMigration restricts a migration to the engines where it owns history.
type DialectMigration interface {
	Migration
	// AppliesTo reports whether the migration belongs in this dialect's history.
	AppliesTo(dialect string) bool
}

// Editor records the ordered changes in one migration direction.
type Editor struct {
	dialect string
	steps   []operation
}

// operation retains identifiers and column definitions until the entire direction is ready to validate.
type operation struct {
	kind, table, name string
	columns           []Column
	keys              []string
	concurrent        bool
	constraint        *constraintDefinition
}

// Column describes a stored value and its constraints.
type Column struct {
	name, kind                                         string
	size                                               int
	nullable, primary, unique, now, cascade, reference bool
	value                                              any
	parent, key                                        string
}

// ID declares a database-generated integer primary key.
func ID(name string) Column { return Column{name: name, kind: "id", primary: true} }

// ForeignID declares an integer compatible with ID on each engine.
func ForeignID(name string) Column { return Column{name: name, kind: "foreignID"} }

// Boolean declares a truth value.
func Boolean(name string) Column { return Column{name: name, kind: "boolean"} }

// BigInteger stores signed 64-bit counters and identifiers across dialects.
func BigInteger(name string) Column { return Column{name: name, kind: "bigInteger"} }

// Integer declares a signed integer column.
func Integer(name string) Column { return Column{name: name, kind: "integer"} }

// String declares a variable-length character column.
func String(name string, length int) Column { return Column{name: name, kind: "string", size: length} }

// Text declares a variable-length text column.
func Text(name string) Column { return Column{name: name, kind: "text"} }

// Timestamp declares a timestamp column.
func Timestamp(name string) Column { return Column{name: name, kind: "timestamp"} }

// DateTime stores a calendar date and time without a time zone.
func DateTime(name string) Column { return Column{name: name, kind: "datetime"} }

// Nullable permits NULL values.
func (c Column) Nullable() Column { c.nullable = true; return c }

// PrimaryKey identifies the row by this column.
func (c Column) PrimaryKey() Column { c.primary = true; return c }

// Unique requires distinct non-NULL values in this column.
func (c Column) Unique() Column { c.unique = true; return c }

// Default supplies a string, signed integer or boolean literal compatible with the column.
func (c Column) Default(value any) Column { c.value = value; return c }

// CurrentTimestamp evaluates the clock when a row is inserted.
func (c Column) CurrentTimestamp() Column { c.now = true; return c }

// References requires the value to exist in the specified parent column.
func (c Column) References(table, key string) Column {
	c.parent = table
	c.key = key
	c.reference = true
	return c
}

// CascadeOnDelete deletes referencing rows when the parent is removed.
func (c Column) CascadeOnDelete() Column { c.cascade = true; return c }

// Dialect reports "postgres", "sqlite", or "mysql" for engine-specific operations.
// MySQL and MariaDB share the "mysql" dialect.
func (s *Editor) Dialect() string { return s.dialect }

// CreateTable creates a table with its columns and foreign keys.
func (s *Editor) CreateTable(name string, columns ...Column) {
	s.steps = append(s.steps, operation{kind: "create", table: name, columns: slices.Clone(columns)})
}

// DropTable removes a table.
func (s *Editor) DropTable(name string) {
	s.steps = append(s.steps, operation{kind: "drop", table: name})
}

// AddColumn adds a column to an existing table.
func (s *Editor) AddColumn(table string, column Column) {
	s.steps = append(s.steps, operation{kind: "add", table: table, columns: []Column{column}})
}

// DropColumn removes a column.
func (s *Editor) DropColumn(table, name string) {
	s.steps = append(s.steps, operation{kind: "dropColumn", table: table, name: name})
}

// IndexChange configures the index operation at its original position in the direction.
type IndexChange struct {
	editor *Editor
	step   int
}

// Concurrently builds or drops an index while the table remains writable. PostgreSQL only.
// The index must be the only operation in this direction and runs outside the migration transaction.
func (index IndexChange) Concurrently() {
	index.editor.steps[index.step].concurrent = true
}

// Index indexes one or more columns in the given order on every supported database.
// On PostgreSQL, call Concurrently to keep the table writable.
func (s *Editor) Index(table, name string, columns ...string) IndexChange {
	return s.index("index", table, name, columns)
}

// UniqueIndex enforces uniqueness of the indexed column combination on every supported database.
// On PostgreSQL, call Concurrently to keep the table writable.
func (s *Editor) UniqueIndex(table, name string, columns ...string) IndexChange {
	return s.index("unique", table, name, columns)
}

// DropIndex removes a named index from its table on every supported database.
// The runner uses the owning table to resolve same-named indexes in different schemas.
// On PostgreSQL, call Concurrently to keep the table writable.
func (s *Editor) DropIndex(table, name string) IndexChange {
	return s.index("dropIndex", table, name, nil)
}

// index binds modifiers to the declared operation even if more steps are appended.
func (s *Editor) index(kind, table, name string, keys []string) IndexChange {
	s.steps = append(s.steps, operation{kind: kind, table: table, name: name, keys: slices.Clone(keys)})
	return IndexChange{editor: s, step: len(s.steps) - 1}
}

// Noop preserves an intentionally empty historical direction and its normal history write.
func (s *Editor) Noop() { s.steps = append(s.steps, operation{kind: "noop"}) }

// SQL passes one complete statement to the active driver, including embedded semicolons.
// On PostgreSQL and SQLite the runner manages the transaction. Use Concurrently on a PostgreSQL
// index operation when the index must build or drop outside that transaction.
func (s *Editor) SQL(statement string) {
	s.steps = append(s.steps, operation{kind: "sql", name: statement})
}

// Statements validates and renders one direction before any statement executes.
func Statements(driver string, direction func(*Editor)) ([]string, error) {
	plan, err := Compile(driver, direction)
	return plan.Statements, err
}

// Plan describes the SQL and execution requirements of one validated migration direction.
type Plan struct {
	Statements      []string
	ConcurrentIndex *ConcurrentIndex
	// IndexDrops maps statement positions to the owning tables on engines whose DROP INDEX syntax omits the table.
	IndexDrops map[int]IndexTarget
}

// IndexTarget identifies a named index within its declared table's namespace.
type IndexTarget struct {
	Table, Name string
}

// ConcurrentIndex identifies the PostgreSQL index to reconcile before recording history.
type ConcurrentIndex struct {
	Table, Name  string
	Columns      []string
	Unique, Drop bool
}

// Compile validates the whole direction before the runner chooses a transaction boundary.
func Compile(driver string, direction func(*Editor)) (Plan, error) {
	s := Editor{dialect: driver}
	switch driver {
	case "sqlite3":
		s.dialect = "sqlite"
	case "postgresql":
		s.dialect = "postgres"
	case "mariadb":
		s.dialect = "mysql"
	case "sqlite", "postgres", "mysql":
	default:
		return Plan{}, fmt.Errorf("unsupported migration driver %q", driver)
	}
	direction(&s)
	if len(s.steps) == 0 {
		return Plan{}, fmt.Errorf("empty migration direction")
	}
	var plan Plan
	for i, step := range s.steps {
		if step.kind == "noop" {
			if len(s.steps) != 1 {
				return Plan{}, fmt.Errorf("Noop must be the only migration operation")
			}
			return Plan{}, nil
		}
		if step.concurrent {
			if s.dialect != "postgres" {
				return Plan{}, fmt.Errorf("Concurrently requires PostgreSQL, got %s", s.dialect)
			}
			if len(s.steps) != 1 {
				return Plan{}, fmt.Errorf("a concurrent index must be the only operation in its migration direction")
			}
			plan.ConcurrentIndex = &ConcurrentIndex{Table: step.table, Name: step.name, Columns: step.keys, Unique: step.kind == "unique", Drop: step.kind == "dropIndex"}
		}
		sql, err := s.render(step)
		if err != nil {
			return Plan{}, fmt.Errorf("operation %d: %w", i+1, err)
		}
		if step.kind == "dropIndex" && s.dialect != "mysql" {
			if plan.IndexDrops == nil {
				plan.IndexDrops = make(map[int]IndexTarget)
			}
			plan.IndexDrops[i] = IndexTarget{Table: step.table, Name: step.name}
		}
		plan.Statements = append(plan.Statements, sql)
	}
	return plan, nil
}

// identifier limits portable names to a length every supported engine preserves.
var identifier = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z_0-9]{0,62}$`)

// quote protects identifiers that are also SQL keywords.
func (s *Editor) quote(name string) string {
	if s.dialect == "mysql" {
		return "`" + name + "`"
	}
	return `"` + name + `"`
}

// render converts one validated operation to its engine-specific statement.
func (s *Editor) render(op operation) (string, error) {
	if op.kind == "sql" {
		if strings.TrimSpace(op.name) == "" {
			return "", fmt.Errorf("empty SQL statement")
		}
		if controlsTransaction(op.name, s.dialect) {
			return "", fmt.Errorf("the migration runner manages the %s transaction; remove the transaction-control statement", s.dialect)
		}
		return op.name, nil
	}
	if !identifier.MatchString(op.table) {
		return "", fmt.Errorf("invalid table %q", op.table)
	}
	table := s.quote(op.table)
	switch op.kind {
	case "create", "add":
		if len(op.columns) == 0 {
			return "", fmt.Errorf("table %s needs columns", op.table)
		}
		var defs, refs []string
		seen := map[string]bool{}
		primary := ""
		for _, c := range op.columns {
			if c.primary {
				if primary != "" {
					return "", fmt.Errorf("columns %q and %q each declare a primary key; use a table-level constraint in SQL for a composite key", primary, c.name)
				}
				primary = c.name
			}
			if seen[strings.ToLower(c.name)] {
				return "", fmt.Errorf("duplicate column %q", c.name)
			}
			seen[strings.ToLower(c.name)] = true
			def, ref, err := s.column(c)
			if err != nil {
				return "", err
			}
			if c.unique {
				indexName := "idx_" + op.table + "_" + c.name
				if s.dialect == "mysql" && identifier.MatchString(indexName) {
					refs = append(refs, "UNIQUE KEY "+s.quote(indexName)+" ("+s.quote(c.name)+")")
				} else {
					def += " UNIQUE"
				}
			}
			defs = append(defs, def)
			if ref != "" {
				constraint := "fk_" + op.table + "_" + c.name
				if s.dialect == "mysql" && identifier.MatchString(constraint) {
					ref = "CONSTRAINT " + s.quote(constraint) + " " + ref
				}
				refs = append(refs, ref)
			}
		}
		if op.kind == "create" {
			return "CREATE TABLE " + table + " (" + strings.Join(append(defs, refs...), ", ") + ")", nil
		}
		c := op.columns[0]
		if c.primary || c.reference || c.now || c.unique {
			return "", fmt.Errorf("adding a key, reference or clock default requires a table migration")
		}
		return "ALTER TABLE " + table + " ADD COLUMN " + defs[0], nil
	case "drop":
		return "DROP TABLE " + table, nil
	}
	if !identifier.MatchString(op.name) {
		return "", fmt.Errorf("invalid name %q", op.name)
	}
	name := s.quote(op.name)
	if op.concurrent {
		name = "CONCURRENTLY " + name
	}
	switch op.kind {
	case "foreignKey", "check", "validateConstraint", "dropConstraint":
		return s.renderConstraint(op, table, name)
	case "dropColumn":
		return "ALTER TABLE " + table + " DROP COLUMN " + name, nil
	case "dropIndex":
		sql := "DROP INDEX " + name
		if s.dialect == "mysql" {
			sql += " ON " + table
		}
		return sql, nil
	default:
		if len(op.keys) == 0 {
			return "", fmt.Errorf("index %s needs columns", op.name)
		}
		keys := make([]string, len(op.keys))
		for i, key := range op.keys {
			if !identifier.MatchString(key) {
				return "", fmt.Errorf("invalid index column %q", key)
			}
			keys[i] = s.quote(key)
		}
		prefix := "CREATE INDEX "
		if op.kind == "unique" {
			prefix = "CREATE UNIQUE INDEX "
		}
		return prefix + name + " ON " + table + " (" + strings.Join(keys, ", ") + ")", nil
	}
}

// column emits the foreign key as a table constraint so MySQL enforces it.
func (s *Editor) column(c Column) (string, string, error) {
	if !identifier.MatchString(c.name) {
		return "", "", fmt.Errorf("invalid column %q", c.name)
	}
	kind := ""
	switch c.kind {
	case "id":
		switch s.dialect {
		case "mysql":
			kind = "BIGINT UNSIGNED AUTO_INCREMENT"
		case "postgres":
			kind = "BIGSERIAL"
		default:
			kind = "INTEGER"
		}
	case "foreignID":
		kind = "BIGINT"
		if s.dialect == "mysql" {
			kind += " UNSIGNED"
		} else if s.dialect == "sqlite" {
			kind = "INTEGER"
		}
	case "string":
		if c.size < 1 || c.size > 65535 {
			return "", "", fmt.Errorf("invalid string length %d", c.size)
		}
		kind = "VARCHAR(" + strconv.Itoa(c.size) + ")"
		if s.dialect == "sqlite" {
			kind = "TEXT"
		}
	case "boolean":
		kind = "BOOLEAN"
		if s.dialect == "sqlite" {
			kind = "INTEGER"
		}
	case "bigInteger":
		kind = "BIGINT"
	case "integer":
		kind = "INTEGER"
	case "text":
		kind = "TEXT"
	case "datetime":
		kind = "DATETIME"
		if s.dialect == "postgres" {
			kind = "TIMESTAMP WITHOUT TIME ZONE"
		}
	case "timestamp":
		kind = "TIMESTAMP"
		if s.dialect == "postgres" {
			kind = "TIMESTAMPTZ"
		} else if s.dialect == "sqlite" {
			kind = "DATETIME"
		}
	default:
		return "", "", fmt.Errorf("invalid column type")
	}
	def := s.quote(c.name) + " " + kind
	if c.nullable && c.primary {
		return "", "", fmt.Errorf("nullable primary key %q", c.name)
	}
	if !c.nullable {
		def += " NOT NULL"
	} else {
		def += " NULL"
	}
	if c.primary {
		def += " PRIMARY KEY"
		if c.kind == "id" && s.dialect == "sqlite" {
			def += " AUTOINCREMENT"
		}
	}
	if c.now {
		if (c.kind != "timestamp" && c.kind != "datetime") || c.value != nil {
			return "", "", fmt.Errorf("invalid timestamp default on %q", c.name)
		}
		def += " DEFAULT CURRENT_TIMESTAMP"
	}
	if c.value != nil {
		switch v := c.value.(type) {
		case int, int8, int16, int32, int64:
			if c.kind != "integer" && c.kind != "bigInteger" {
				return "", "", fmt.Errorf("integer default requires integer column")
			}
			def += " DEFAULT " + fmt.Sprint(v)
		case bool:
			if c.kind != "boolean" {
				return "", "", fmt.Errorf("boolean default requires boolean column")
			}
			def += " DEFAULT " + strconv.FormatBool(v)
		case string:
			if c.kind != "string" && c.kind != "text" {
				return "", "", fmt.Errorf("literal string default requires a text column")
			}

			if strings.ContainsRune(v, 0) {
				return "", "", fmt.Errorf("default contains NUL")
			}
			if s.dialect == "mysql" && (strings.Contains(v, "\\") || c.kind == "text") {
				def += " DEFAULT (CONVERT(X'" + hex.EncodeToString([]byte(v)) + "' USING utf8mb4))"
			} else {
				prefix := " DEFAULT '"
				if s.dialect == "postgres" && strings.Contains(v, "\\") {
					// Escape strings preserve backslashes in either standard_conforming_strings mode.
					prefix = " DEFAULT E'"
					v = strings.ReplaceAll(v, "\\", "\\\\")
				}
				def += prefix + strings.ReplaceAll(v, "'", "''") + "'"
			}
		default:
			return "", "", fmt.Errorf("unsupported default type %T", c.value)
		}
	}
	ref := ""
	if c.reference {
		if !identifier.MatchString(c.parent) || !identifier.MatchString(c.key) {
			return "", "", fmt.Errorf("invalid reference on %q", c.name)
		}
		ref = "FOREIGN KEY (" + s.quote(c.name) + ") REFERENCES " + s.quote(c.parent) + " (" + s.quote(c.key) + ")"
	}
	if c.cascade {
		if ref == "" {
			return "", "", fmt.Errorf("cascade requires reference on %q", c.name)
		}
		ref += " ON DELETE CASCADE"
	}
	return def, ref, nil
}
