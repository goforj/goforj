//go:build integration_migrations

package integration_test

import (
	"strings"
	"testing"

	"github.com/goforj/goforj/migrate"
	"github.com/goforj/goforj/schema"
	"gorm.io/gorm"
)

// testNamedConstraints verifies the data each constraint protects, including PostgreSQL's deferred scan of historical rows.
func testNamedConstraints(t *testing.T, engine string, db *gorm.DB) {
	t.Helper()
	exec := func(sql string) {
		t.Helper()
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE TABLE constraint_accounts (tenant INT, id INT, PRIMARY KEY (tenant, id))")
	t.Cleanup(func() { exec("DROP TABLE constraint_accounts") })
	exec("CREATE TABLE constraint_orders (tenant INT, account INT, amount INT)")
	t.Cleanup(func() { exec("DROP TABLE constraint_orders") })
	exec("INSERT INTO constraint_accounts VALUES (1,1)")
	const invalidFK = "INSERT INTO constraint_orders VALUES (2,1,10)"
	const invalidCheck = "INSERT INTO constraint_orders VALUES (1,1,-1)"
	add := func(s *schema.Editor) {
		fk := s.AddForeignKey("constraint_orders", "fk_account", []string{"tenant", "account"}, "constraint_accounts", []string{"tenant", "id"})
		check := s.AddCheck("constraint_orders", "check_amount", "amount >= 0")
		if s.Dialect() == "postgres" {
			fk.NotValid()
			check.NotValid()
		}
	}
	drop := func(s *schema.Editor) {
		s.DropConstraint("constraint_orders", "check_amount")
		s.DropConstraint("constraint_orders", "fk_account")
	}
	changes := []migrate.Change{change{"add_constraints", add, drop}.registered()}
	run := func(opts migrate.Options) ([]migrate.Result, error) {
		return migrate.Run(t.Context(), db, changes, opts)
	}
	if engine == "postgres" {
		exec(invalidFK)
		exec(invalidCheck)
	}
	if got, err := run(migrate.Options{}); err != nil || len(got) != 1 {
		t.Fatal(got, err)
	}
	for _, sql := range []string{invalidFK, invalidCheck} {
		if err := db.Exec(sql).Error; err == nil {
			t.Fatalf("%s accepted %s", engine, sql)
		}
	}
	exec("INSERT INTO constraint_orders VALUES (1,1,10)")
	down := migrate.Options{Rollback: true, Step: 1}
	if engine == "postgres" {
		changes = append(changes, change{"validate_constraints", func(s *schema.Editor) {
			s.ValidateConstraint("constraint_orders", "fk_account")
			s.ValidateConstraint("constraint_orders", "check_amount")
		}, func(s *schema.Editor) { drop(s); add(s) }}.registered())
		for _, tc := range []struct{ name, repair string }{
			{"fk_account", "UPDATE constraint_orders SET tenant=1 WHERE tenant=2"},
			{"check_amount", "UPDATE constraint_orders SET amount=0 WHERE amount<0"},
		} {
			if _, err := run(migrate.Options{}); err == nil || !strings.Contains(err.Error(), tc.name) {
				t.Fatalf("validate %s: %v", tc.name, err)
			}
			exec(tc.repair)
		}
		if got, err := run(migrate.Options{}); err != nil || len(got) != 1 || got[0].Name != "validate_constraints" {
			t.Fatal(got, err)
		}
		validations := func(want int) {
			t.Helper()
			var got int
			if err := db.Raw("SELECT COUNT(*) FROM pg_constraint WHERE conrelid='constraint_orders'::regclass AND convalidated").Row().Scan(&got); err != nil || got != want {
				t.Fatalf("validated constraints: %d, want %d, error %v", got, want, err)
			}
		}
		validations(2)
		if got, err := run(down); err != nil || len(got) != 1 || got[0].Name != "validate_constraints" {
			t.Fatal(got, err)
		}
		validations(0)
	}
	if got, err := run(down); err != nil || len(got) != 1 || got[0].Name != "add_constraints" {
		t.Fatal(got, err)
	}
	exec(invalidFK)
	exec(invalidCheck)
}
