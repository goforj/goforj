package fingerprint

import "testing"

// TestStatementOperationMatrix preserves the operation cases from the v0.45.5 database template.
func TestStatementOperationMatrix(t *testing.T) {
	cases := map[string]string{
		"SELECT * FROM users":              "query",
		"with recent as (select 1) select": "query",
		"INSERT INTO users VALUES (1)":     "create",
		"UPDATE users SET name='a'":        "update",
		"DELETE FROM users":                "delete",
		"BEGIN":                            "other",
	}
	for sql, want := range cases {
		if got, _ := Statement(sql); got != want {
			t.Fatalf("Statement(%q) operation = %q, want %q", sql, got, want)
		}
	}
}

// TestStatementTargetMatrix preserves the target cases from the v0.45.5 database template.
func TestStatementTargetMatrix(t *testing.T) {
	cases := map[string]string{
		"SELECT * FROM users":                                             "users",
		"SELECT * FROM `auth_sessions` WHERE id = 1":                      "auth_sessions",
		"INSERT INTO users VALUES (1)":                                    "users",
		"UPDATE users SET name='a'":                                       "users",
		"DELETE FROM users WHERE id = 1":                                  "users",
		"WITH recent AS (SELECT 1) SELECT * FROM monitor_checks LIMIT 10": "monitor_checks",
		"SHOW TABLES":              "tables",
		"PRAGMA table_info(users)": "table_info",
		"BEGIN":                    "other",
		"":                         "unknown",
	}
	for sql, want := range cases {
		if _, got := Statement(sql); got != want {
			t.Fatalf("Statement(%q) target = %q, want %q", sql, got, want)
		}
	}
}

// TestStatementEdges retains released labels for incomplete SQL, punctuation, and heuristic parsing limits.
func TestStatementEdges(t *testing.T) {
	for _, test := range []struct {
		name, sql, operation, target string
	}{
		{"blank", "", "other", "unknown"},
		{"unicode whitespace", " \t\n\u00a0\u2003", "other", "unknown"},
		{"mixed whitespace and case", "\u2003sElEcT\tid\nFrOm\u00a0Users\u2003", "query", "users"},
		{"select without target", "SELECT 1", "query", "other"},
		{"select missing identifier", "SELECT * FROM", "query", "other"},
		{"update missing identifier", "UPDATE", "update", "other"},
		{"insert without into", "INSERT users VALUES (1)", "create", "other"},
		{"replace", "REPLACE INTO users VALUES (1)", "create", "users"},
		{"replace without into", "REPLACE users VALUES (1)", "create", "other"},
		{"delete without from", "DELETE users", "delete", "other"},
		{"pragma without argument", "PRAGMA", "query", "other"},
		{"show without argument", "SHOW", "query", "other"},
		{"describe", "DESCRIBE `Accounts`;", "query", "accounts"},
		{"explain", "EXPLAIN SELECT * FROM users", "query", "select"},
		{"unknown operation", "ALTER TABLE users ADD name text", "other", "other"},
		{"operation uses prefix", "SELECTED FROM users", "query", "users"},
		{"delete uses prefix", "DELETE_ONLY FROM users", "delete", "users"},
		{"target needs exact keyword", "UPDATE_ONLY users", "update", "other"},
		{"into needs exact keyword", "INSERT INTO_ONLY users", "create", "other"},
		{"pragma needs exact keyword", "PRAGMATIC users", "query", "other"},
		{"qualified identifier", "SELECT * FROM `public`.`Users`;", "query", "users"},
		{"multiple qualifiers", "SELECT * FROM catalog.public.Users", "query", "public.users"},
		{"leading dot", "SELECT * FROM .Users,", "query", "users"},
		{"repeated leading dots", "SELECT * FROM ...Users", "query", ".users"},
		{"punctuation order", "SELECT * FROM users;,", "query", "users;"},
		{"function argument", "PRAGMA main.table_info(users)", "query", "table_info"},
		{"empty identifier", "SELECT * FROM ''", "query", "other"},
		{"empty command argument", "SHOW ''", "query", ""},
		{"empty first target", "SELECT FROM '' FROM users", "query", "other"},
		{"quoted identifier space", `SELECT * FROM "user accounts"`, "query", "user"},
		{"unicode upper mapping", "ınsert ınto Kullanıcılar", "create", "kullanıcılar"},
		{"leading comment", "-- trace\nSELECT * FROM users", "other", "other"},
		{"cte first from", "WITH recent AS (SELECT * FROM tenants) SELECT * FROM recent", "query", "tenants"},
		{"cte update", "WITH recent AS (SELECT * FROM tenants) UPDATE users SET active = 1", "query", "tenants"},
		{"keyword inside literal", "SELECT 'x FROM secret_customer_123' FROM users", "query", "secret_customer_123"},
	} {
		t.Run(test.name, func(t *testing.T) {
			operation, target := Statement(test.sql)
			if operation != test.operation || target != test.target {
				t.Fatalf("Statement(%q) = (%q, %q), want (%q, %q)", test.sql, operation, target, test.operation, test.target)
			}
		})
	}
}
