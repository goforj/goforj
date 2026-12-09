package schema

import (
	"strings"
	"testing"
)

// TestStatementsRejectInvalidDirections ensures validation never exposes partial SQL.
func TestStatementsRejectInvalidDirections(t *testing.T) {
	cases := map[string]func(*Editor){
		"noop with DDL":         func(s *Editor) { s.Noop(); s.DropTable("a") },
		"DDL before noop":       func(s *Editor) { s.DropTable("a"); s.Noop() },
		"empty direction":       func(*Editor) {},
		"empty SQL":             func(s *Editor) { s.SQL(" ") },
		"invalid table":         func(s *Editor) { s.DropTable("a.b") },
		"empty table":           func(s *Editor) { s.CreateTable("a") },
		"duplicate column":      func(s *Editor) { s.CreateTable("a", Text("id"), Text("ID")) },
		"invalid column":        func(s *Editor) { s.AddColumn("a", Text("bad name")) },
		"invalid type":          func(s *Editor) { s.AddColumn("a", Column{name: "x"}) },
		"invalid length":        func(s *Editor) { s.AddColumn("a", String("n", 0)) },
		"oversized length":      func(s *Editor) { s.AddColumn("a", String("n", 65536)) },
		"nullable key":          func(s *Editor) { s.CreateTable("a", ID("id").Nullable()) },
		"add key":               func(s *Editor) { s.AddColumn("a", ID("id")) },
		"add reference":         func(s *Editor) { s.AddColumn("a", ForeignID("id").References("b", "id")) },
		"add clock":             func(s *Editor) { s.AddColumn("a", Timestamp("t").CurrentTimestamp()) },
		"invalid index":         func(s *Editor) { s.DropIndex("a", "a-b") },
		"empty index":           func(s *Editor) { s.Index("a", "idx") },
		"invalid index column":  func(s *Editor) { s.Index("a", "idx", "1") },
		"invalid clock":         func(s *Editor) { s.CreateTable("a", Text("x").CurrentTimestamp()) },
		"two defaults":          func(s *Editor) { s.CreateTable("a", Timestamp("x").CurrentTimestamp().Default("x")) },
		"int default":           func(s *Editor) { s.AddColumn("a", Text("x").Default(3)) },
		"bool default":          func(s *Editor) { s.AddColumn("a", Text("x").Default(true)) },
		"string default":        func(s *Editor) { s.AddColumn("a", Boolean("x").Default("true")) },
		"nul default":           func(s *Editor) { s.AddColumn("a", Text("x").Default("\x00")) },
		"invalid default type":  func(s *Editor) { s.AddColumn("a", Text("x").Default([]byte("x"))) },
		"invalid reference":     func(s *Editor) { s.CreateTable("a", Integer("x").References("", "id")) },
		"invalid reference key": func(s *Editor) { s.CreateTable("a", Integer("x").References("b", "")) },
		"orphaned cascade":      func(s *Editor) { s.CreateTable("a", Integer("x").CascadeOnDelete()) },
	}
	for name, dir := range cases {
		t.Run(name, func(t *testing.T) {
			if sql, err := Statements("postgres", dir); err == nil || sql != nil {
				t.Fatalf("got %v, %v", sql, err)
			}
		})
	}
	if _, err := Statements("other", nil); err == nil {
		t.Fatal("unknown driver accepted")
	}
}

// TestDialectCompilation checks aliases and quotes identifiers, defaults and raw statements independently.
func TestDialectCompilation(t *testing.T) {
	for input, dialect := range map[string]string{"mariadb": "mysql", "mysql": "mysql", "postgresql": "postgres", "postgres": "postgres", "sqlite3": "sqlite", "sqlite": "sqlite"} {
		t.Run(input, func(t *testing.T) {
			sql, err := Statements(input, func(s *Editor) {
				if s.Dialect() != dialect {
					t.Fatal(s.Dialect())
				}
				s.CreateTable("order", ID("id"), Text("value").Default("a\\b'c"), Timestamp("created").CurrentTimestamp(), Integer("amount").Default(-1), Boolean("flag").Default(true))
				s.UniqueIndex("order", "idx", "id", "value")
				s.DropIndex("order", "idx")
				s.SQL("SELECT 'x;y'")
			})
			if err != nil || len(sql) != 4 || sql[3] != "SELECT 'x;y'" {
				t.Fatal(sql, err)
			}
			if dialect == "mysql" {
				if !strings.Contains(sql[0], "X'615c622763'") || sql[2] != "DROP INDEX `idx` ON `order`" {
					t.Fatal(sql)
				}
			} else if !strings.Contains(sql[0], `"order"`) || sql[2] != `DROP INDEX "idx"` {
				t.Fatal(sql)
			}
		})
	}
}
