package fingerprint

import (
	"strings"
	"testing"
)

// TestNormalizeDBQueryFingerprint preserves the established SQL normalization contract.
func TestNormalizeDBQueryFingerprint(t *testing.T) {
	cases := map[string]string{
		"SELECT * FROM users WHERE email = 'a@example.com' AND org_id = 42":                              "select * from users where email = ? and org_id = ?",
		`SELECT * FROM users WHERE email = "a@example.com" AND status = $1`:                              "select * from users where email = ? and status = ?",
		"SELECT * FROM users WHERE id IN (1, 2, 3, 4)":                                                   "select * from users where id in (?)",
		"INSERT INTO users (name, age) VALUES ('chris', 42)":                                             "insert into users (name, age) values (?)",
		"UPDATE users SET last_seen_at = :last_seen_at WHERE id = @id":                                   "update users set last_seen_at = ? where id = ?",
		"  SELECT   *  FROM   users\tWHERE id = 1  ":                                                     "select * from users where id = ?",
		"SELECT c.id,\n c.monitor_id,\n c.checked_at FROM monitor_checks c WHERE c.monitor_id IN (1, 2)": "select c.id, c.monitor_id, c.checked_at from monitor_checks c where c.monitor_id in (?)",
		"SELECT ((a)), b[1], f(g(x)) FROM t":                                                             "select ( (a)), b [ ?], f (g (x)) from t",
	}
	for sql, want := range cases {
		if got := normalize(sql, false); got != want {
			t.Fatalf("normalize(%q): got %q want %q", sql, got, want)
		}
	}
}

// TestFingerprintDBQueryStableForEquivalentShapes preserves the established SQL normalization contract.
func TestFingerprintDBQueryStableForEquivalentShapes(t *testing.T) {
	a := "SELECT * FROM users WHERE email = 'a@example.com' AND org_id = 42"
	b := "SELECT * FROM users WHERE email = 'b@example.com' AND org_id = 99"

	if gotA, gotB := SQL(a), SQL(b); gotA != gotB {
		t.Fatalf("fingerprints differ: %q vs %q", gotA, gotB)
	}
}

// TestFingerprintDBQueryHashesSuspiciousResidualEntropy preserves the established SQL normalization contract.
func TestFingerprintDBQueryHashesSuspiciousResidualEntropy(t *testing.T) {
	cases := []string{
		"SELECT * FROM users WHERE request_id = 123e4567-e89b-12d3-a456-426614174000",
		"SELECT * FROM uploads WHERE blob_key = abcdef0123456789abcdef0123456789abcdef0123456789",
		"SELECT * FROM sessions WHERE opaque = thisisaverylongresidualtokenthatshouldnotbecomeametricshape",
	}

	for _, sql := range cases {
		if got := SQL(sql); got == "unknown" || got == "" {
			t.Fatalf("SQL(%q): got %q, want stable hash", sql, got)
		}
	}
}

// TestFingerprintDBQueryHashesOversizedNormalizedShape preserves the established SQL normalization contract.
func TestFingerprintDBQueryHashesOversizedNormalizedShape(t *testing.T) {
	sql := "SELECT * FROM audit_log WHERE " + strings.Repeat("field = ? OR ", 80) + "id = ?"
	if got := SQL(sql); got == "unknown" || got == "" {
		t.Fatalf("SQL(oversized): got %q, want stable hash", got)
	}
}

// TestDBQueryShapeLabelTruncatesSafeShapes preserves the established SQL normalization contract.
func TestDBQueryShapeLabelTruncatesSafeShapes(t *testing.T) {
	sql := "SELECT * FROM audit_log WHERE " + strings.Repeat("status = ? OR ", 12) + "id = ?"
	got := Label(sql)
	if got == "unknown" {
		t.Fatalf("Label(%q): got unknown unexpectedly", sql)
	}
	if len(got) > dbMaxQueryShapeLength {
		t.Fatalf("Label length = %d, want <= %d", len(got), dbMaxQueryShapeLength)
	}
	if !strings.HasSuffix(got, "...") {
		t.Fatalf("Label(%q): expected ellipsis, got %q", sql, got)
	}
}

// TestDBQueryShapeLabelNormalizesRepresentativeQueries preserves the established SQL normalization contract.
func TestDBQueryShapeLabelNormalizesRepresentativeQueries(t *testing.T) {
	cases := []struct {
		name         string
		sql          string
		wantContains []string
		wantAbsent   []string
		wantExact    string
	}{
		{
			name:         "select with aliases and in list",
			sql:          "SELECT c.id, c.monitor_id, c.checked_at, c.status, c.duration_ms FROM monitor_checks c WHERE c.monitor_id IN (1, 2) ORDER BY c.checked_at DESC",
			wantContains: []string{"select c.id, c.monitor_id, c.checked_at", "where c.monitor_id in (?)", "order by c.checked_at desc"},
		},
		{
			name:         "uuid literal is parameterized",
			sql:          "SELECT * FROM users WHERE request_id = 123e4567-e89b-12d3-a456-426614174000",
			wantContains: []string{"request_id = ?"},
			wantAbsent:   []string{"123e4567-e89b-12d3-a456-426614174000"},
		},
		{
			name:         "long blob token is parameterized",
			sql:          "SELECT * FROM uploads WHERE blob_key = abcdef0123456789abcdef0123456789abcdef0123456789",
			wantContains: []string{"blob_key = ?"},
			wantAbsent:   []string{"abcdef0123456789abcdef0123456789abcdef0123456789"},
		},
		{
			name:         "long opaque token is parameterized",
			sql:          "SELECT * FROM sessions WHERE opaque = thisisaverylongresidualtokenthatshouldnotbecomeametricshape",
			wantContains: []string{"opaque = ?"},
			wantAbsent:   []string{"thisisaverylongresidualtokenthatshouldnotbecomeametricshape"},
		},
		{
			name:         "insert values are collapsed",
			sql:          "INSERT INTO monitor_checks (monitor_id, status, metadata) VALUES (1, 'up', '{\"ok\":true}')",
			wantContains: []string{"insert into monitor_checks (monitor_id, status, metadata) values (?)"},
			wantAbsent:   []string{"{\"ok\":true}", "'up'"},
		},
		{
			name:         "named placeholders are normalized",
			sql:          "UPDATE monitors SET last_checked_at = :last_checked_at, status = @status WHERE id = @id",
			wantContains: []string{"update monitors set last_checked_at = ?, status = ? where id = ?"},
			wantAbsent:   []string{":last_checked_at", "@status", "@id"},
		},
		{
			name:         "postgres placeholders are normalized",
			sql:          "SELECT * FROM incidents WHERE monitor_id = $1 AND status = $2",
			wantContains: []string{"where monitor_id = ? and status = ?"},
			wantAbsent:   []string{"$1", "$2"},
		},
		{
			name:         "cte remains readable",
			sql:          "WITH recent AS (SELECT * FROM incidents WHERE monitor_id = 42) SELECT * FROM recent WHERE resolved_at IS NULL",
			wantContains: []string{"with recent as (select * from incidents where monitor_id = ?)", "select * from recent where resolved_at is null"},
		},
		{
			name:         "join with limit and offset stays shaped",
			sql:          "SELECT m.id, i.summary FROM monitors m LEFT JOIN incidents i ON i.monitor_id = m.id WHERE m.enabled = true ORDER BY m.created_at DESC LIMIT 10 OFFSET 3",
			wantContains: []string{"select m.id, i.summary from monitors m left join incidents i on i.monitor_id = m.id", "where m.enabled = true", "limit ? offset ?"},
		},
		{
			name:         "union all remains readable",
			sql:          "SELECT id FROM monitors WHERE id = 1 UNION ALL SELECT id FROM monitors WHERE id = 2",
			wantContains: []string{"select id from monitors where id = ? union all select id from monitors where id = ?"},
		},
		{
			name:         "case expression keeps placeholders",
			sql:          "SELECT CASE WHEN status = 'up' THEN 1 ELSE 0 END AS healthy FROM monitors WHERE id = 9",
			wantContains: []string{"select case when status = ? then ? else ? end as healthy from monitors where id = ?"},
			wantAbsent:   []string{"'up'", "9"},
		},
		{
			name:         "insert on conflict stays shaped",
			sql:          "INSERT INTO monitors (id, name) VALUES (1, 'api') ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name",
			wantContains: []string{"insert into monitors (id, name) values (?) on conflict (id) do update set name = excluded.name"},
			wantAbsent:   []string{"'api'"},
		},
		{
			name:         "update returning stays shaped",
			sql:          "UPDATE incidents SET resolved_at = NOW(), summary = 'ok' WHERE id = 41 RETURNING id, resolved_at",
			wantContains: []string{"update incidents set resolved_at = now (), summary = ? where id = ? returning id, resolved_at"},
			wantAbsent:   []string{"'ok'", "41"},
		},
		{
			name:         "delete with returning stays shaped",
			sql:          "DELETE FROM alerts WHERE monitor_id IN (1,2,3) RETURNING id",
			wantContains: []string{"delete from alerts where monitor_id in (?) returning id"},
		},
		{
			name:         "json path query stays shaped",
			sql:          "SELECT payload->>'status' FROM checks WHERE payload->>'request_id' = 'abc123'",
			wantContains: []string{"select payload - > > ? from checks where payload - > > ? = ?"},
		},
		{
			name:      "blank query is unknown",
			sql:       "   ",
			wantExact: "unknown",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Label(tc.sql)
			if tc.wantExact != "" {
				if got != tc.wantExact {
					t.Fatalf("Label(%q): got %q want %q", tc.sql, got, tc.wantExact)
				}
				return
			}
			if got == "unknown" {
				t.Fatalf("Label(%q): got unknown unexpectedly", tc.sql)
			}
			if strings.Contains(got, "\n") {
				t.Fatalf("Label(%q): got multiline shape %q", tc.sql, got)
			}
			if len(got) > dbMaxQueryShapeLength {
				t.Fatalf("Label(%q): length = %d, want <= %d", tc.sql, len(got), dbMaxQueryShapeLength)
			}
			for _, want := range tc.wantContains {
				if !strings.Contains(got, want) {
					t.Fatalf("Label(%q): got %q, want substring %q", tc.sql, got, want)
				}
			}
			for _, unwanted := range tc.wantAbsent {
				if strings.Contains(got, unwanted) {
					t.Fatalf("Label(%q): got %q, unexpected substring %q", tc.sql, got, unwanted)
				}
			}
		})
	}
}

// TestDBQueryInspectShapeDoesNotFallBackForUnsafeShapes preserves the established SQL normalization contract.
func TestDBQueryInspectShapeDoesNotFallBackForUnsafeShapes(t *testing.T) {
	sql := "SELECT * FROM users WHERE request_id = 123e4567-e89b-12d3-a456-426614174000"
	got := Inspect(sql)
	if got == "unknown" {
		t.Fatalf("Inspect(%q): got unknown unexpectedly", sql)
	}
	if !strings.Contains(got, "request_id = ?") {
		t.Fatalf("Inspect(%q): got %q", sql, got)
	}
}

// TestDBQueryInspectShapeTruncatesOversizedShapes preserves the established SQL normalization contract.
func TestDBQueryInspectShapeTruncatesOversizedShapes(t *testing.T) {
	sql := "SELECT * FROM audit_log WHERE " + strings.Repeat("field = ? OR ", 220) + "id = ?"
	got := Inspect(sql)
	if got == "unknown" {
		t.Fatalf("Inspect(%q): got unknown unexpectedly", sql)
	}
	if len(got) > dbMaxInspectQueryShapeLength {
		t.Fatalf("Inspect length = %d, want <= %d", len(got), dbMaxInspectQueryShapeLength)
	}
	if !strings.HasSuffix(got, "...") {
		t.Fatalf("Inspect(%q): expected ellipsis, got %q", sql, got)
	}
}

// TestFingerprintGolden protects the exact grouping keys used by existing metric series.
func TestFingerprintGolden(t *testing.T) {
	for _, tc := range []struct{ query, want string }{
		{"", "unknown"},
		{" \n\t ", "unknown"},
		{"SELECT * FROM users WHERE email = 'a@example.com' AND org_id = 42", "64a5a730"},
		{"SELECT * FROM users WHERE request_id = 123e4567-e89b-12d3-a456-426614174000", "4242d5fa"},
		{"SELECT * FROM users WHERE id IN (1, 2, 3)", "63b53cba"},
	} {
		if got := SQL(tc.query); got != tc.want {
			t.Errorf("SQL(%q) = %q, want %q", tc.query, got, tc.want)
		}
	}
}

// TestShapeBounds preserves separate metric and inspection limits without changing their byte truncation contract.
func TestShapeBounds(t *testing.T) {
	for _, tc := range []struct {
		name  string
		shape func(string) string
		limit int
	}{
		{"metric", Label, 160},
		{"inspect", Inspect, 2048},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.shape(" \n\t"); got != "unknown" {
				t.Fatalf("blank shape = %q", got)
			}
			for _, length := range []int{tc.limit - 1, tc.limit, tc.limit + 1} {
				query := strings.Repeat("a ", length)[:length-1] + "a"
				got := tc.shape(query)
				want := query
				if len(query) > tc.limit {
					want = strings.TrimSpace(query[:tc.limit-3]) + "..."
				}
				if got != want {
					t.Fatalf("shape at %d bytes = %q, want %q", len(query), got, want)
				}
			}
		})
	}
}
