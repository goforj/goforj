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
		"two primary columns":   func(s *Editor) { s.CreateTable("a", ID("id"), Integer("key").PrimaryKey()) },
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

// TestSignedIntegerDefaults preserves each Go integer width, including full-width BIGINT defaults.
func TestSignedIntegerDefaults(t *testing.T) {
	for _, tc := range []struct {
		value any
		want  string
	}{{int(-1), "-1"}, {int8(-128), "-128"}, {int16(-32768), "-32768"}, {int32(-2147483648), "-2147483648"}, {int64(-9223372036854775808), "-9223372036854775808"}} {
		for _, dialect := range []string{"sqlite", "postgres", "mysql", "mariadb"} {
			sql, err := Statements(dialect, func(s *Editor) {
				s.AddColumn("invoices", BigInteger("balance").Default(tc.value))
			})
			if err != nil || len(sql) != 1 || !strings.HasSuffix(sql[0], " DEFAULT "+tc.want) {
				t.Fatalf("%s default %T: %v, %v", dialect, tc.value, sql, err)
			}
		}
	}
}

// TestTransactionOwnership rejects standalone boundaries before any SQL in the direction executes.
func TestTransactionOwnership(t *testing.T) {
	for _, tc := range []struct {
		dialect, statement string
		reject             bool
	}{
		{"sqlite", "; -- keep the comment\n/* original wrapper */ coMmit;", true},
		{"sqlite", "END TRANSACTION", true},
		{"sqlite", "ROLLBACK TRANSACTION", true},
		{"sqlite", "ROLLBACK TRANSACTION TO SAVEPOINT checkpoint", false},
		{"sqlite", "CREATE TRIGGER audit AFTER INSERT ON items BEGIN SELECT 1; END", false},
		{"sqlite", "/* /* closed here */ COMMIT", true},
		{"postgres", "-- original\rBEGIN WORK", true},
		{"postgres", "/* outer /* nested */ outer */ COMMIT AND CHAIN", true},
		{"postgres", "START /* wrapper */ TRANSACTION", true},
		{"postgres", "PREPARE TRANSACTION 'tx'", true},
		{"postgres", "ABORT", true},
		{"postgres", "ROLLBACK WORK TO checkpoint", false},
		{"postgres", "ROLLBACK", true},
		{"postgres", "PREPARE query AS SELECT 'COMMIT'", false},
		{"postgres", "DO $$ BEGIN PERFORM 1; END; $$", false},
		{"postgres", "-- only a comment about COMMIT", false},
		{"mysql", "START TRANSACTION", false},
	} {
		out, err := Statements(tc.dialect, func(s *Editor) { s.CreateTable("first", ID("id")); s.SQL(tc.statement) })
		if tc.reject {
			if len(out) != 0 || err == nil || !strings.Contains(err.Error(), "manages the") {
				t.Errorf("%s %q: %v %v", tc.dialect, tc.statement, out, err)
			}
		} else if err != nil || len(out) != 2 || out[1] != tc.statement {
			t.Errorf("%s %q: %v %v", tc.dialect, tc.statement, out, err)
		}
	}
}

// TestConcurrentIndexes validates transaction mode before returning any executable SQL.
func TestConcurrentIndexes(t *testing.T) {
	for _, tc := range []struct {
		direction func(*Editor)
		want      string
	}{
		{func(s *Editor) { s.Index("orders", "idx", "amount").Concurrently() }, `CREATE INDEX CONCURRENTLY "idx" ON "orders" ("amount")`},
		{func(s *Editor) { s.UniqueIndex("orders", "idx", "amount").Concurrently() }, `CREATE UNIQUE INDEX CONCURRENTLY "idx" ON "orders" ("amount")`},
		{func(s *Editor) { s.DropIndex("orders", "idx").Concurrently() }, `DROP INDEX CONCURRENTLY "idx"`},
	} {
		plan, err := Compile("postgresql", tc.direction)
		if err != nil || plan.ConcurrentIndex == nil || len(plan.Statements) != 1 || plan.Statements[0] != tc.want {
			t.Fatal(plan, err)
		}
		for _, driver := range []string{"mysql", "mariadb", "sqlite"} {
			if _, err := Compile(driver, tc.direction); err == nil || !strings.Contains(err.Error(), "requires PostgreSQL") {
				t.Fatalf("%s: %v", driver, err)
			}
		}
	}
	mixed := func(s *Editor) {
		first := s.Index("orders", "idx", "amount")
		s.SQL("SELECT 1")
		first.Concurrently()
	}
	if plan, err := Compile("postgres", mixed); err == nil || !strings.Contains(err.Error(), "only operation") || len(plan.Statements) != 0 {
		t.Fatal(plan, err)
	}
}
