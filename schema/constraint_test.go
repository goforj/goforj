package schema

import (
	"strings"
	"testing"
)

// TestNamedConstraintStatements covers dialect-specific syntax and portable composite key order.
func TestNamedConstraintStatements(t *testing.T) {
	direction := func(s *Editor) {
		local := []string{"tenant", "account"}
		parent := []string{"tenant", "id"}
		fk := s.AddForeignKey("orders", "fk", local, "accounts", parent)
		check := s.AddCheck("orders", "positive", "amount > 0")
		local[0], parent[0] = "mutated", "mutated"
		if s.Dialect() == "postgres" {
			fk.NotValid()
			check.NotValid()
			s.ValidateConstraint("orders", "fk")
		}
		s.DropConstraint("orders", "positive")
	}
	for _, driver := range []string{"postgres", "mysql", "mariadb"} {
		got, err := Statements(driver, direction)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{
			`ALTER TABLE "orders" ADD CONSTRAINT "fk" FOREIGN KEY ("tenant", "account") REFERENCES "accounts" ("tenant", "id")`,
			`ALTER TABLE "orders" ADD CONSTRAINT "positive" CHECK (amount > 0)`,
		}
		if driver == "postgres" {
			want[0] += " NOT VALID"
			want[1] += " NOT VALID"
			want = append(want, `ALTER TABLE "orders" VALIDATE CONSTRAINT "fk"`)
		}
		want = append(want, `ALTER TABLE "orders" DROP CONSTRAINT "positive"`)
		expected := strings.Join(want, "\n")
		if driver != "postgres" {
			expected = strings.ReplaceAll(expected, `"`, "`")
		}
		if strings.Join(got, "\n") != expected {
			t.Fatalf("%s: %q, want %q", driver, got, expected)
		}
	}
}

// TestNamedConstraintErrors verifies the whole direction is rejected before any SQL executes.
func TestNamedConstraintErrors(t *testing.T) {
	fk := func(parent string, local, refs []string) func(*Editor) {
		return func(s *Editor) { s.AddForeignKey("orders", "fk", local, parent, refs) }
	}
	cols := []string{"id"}
	check := func(s *Editor) { s.AddCheck("orders", "positive", "amount > 0") }
	for _, tc := range []struct {
		driver, message string
		change          func(*Editor)
	}{
		{"postgres", "referenced table", fk("bad.name", cols, cols)},
		{"postgres", "matching", fk("accounts", nil, nil)},
		{"postgres", "matching", fk("accounts", cols, nil)},
		{"postgres", "foreign key column", fk("accounts", []string{"bad!"}, cols)},
		{"postgres", "foreign key column", fk("accounts", cols, []string{"bad!"})},
		{"postgres", "CHECK expression", func(s *Editor) { s.AddCheck("orders", "positive", " ") }},
		{"postgres", "CHECK expression", func(s *Editor) { s.AddCheck("orders", "positive", "x\x00") }},
		{"sqlite", "rebuild", fk("accounts", cols, cols)},
		{"sqlite", "rebuild", check},
		{"sqlite", "rebuild", func(s *Editor) { s.DropConstraint("orders", "fk") }},
	} {
		got, err := Statements(tc.driver, tc.change)
		if len(got) != 0 || err == nil || !strings.Contains(err.Error(), tc.message) {
			t.Fatalf("%s: %v, %v; want %q", tc.driver, got, err, tc.message)
		}
	}
	for _, driver := range []string{"sqlite", "mysql", "mariadb"} {
		for _, op := range []func(*Editor){
			func(s *Editor) { s.AddCheck("orders", "positive", "amount > 0").NotValid() },
			func(s *Editor) { s.AddForeignKey("orders", "fk", cols, "accounts", cols).NotValid() },
			func(s *Editor) { s.ValidateConstraint("orders", "positive") },
		} {
			if _, err := Statements(driver, op); err == nil || !strings.Contains(err.Error(), "requires PostgreSQL") {
				t.Fatal(driver, err)
			}
		}
	}
}
