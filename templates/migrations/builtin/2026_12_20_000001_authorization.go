package migrations

import (
	"fmt"

	"goforj.dev/schema"
)

// init registers the revision history in the default migration stream.
func init() { Migrations.Add(CreateAuthorization{}) }

// CreateAuthorization owns the role history shared by Apps using this database.
type CreateAuthorization struct{}

// Up preserves case-sensitive identity keys and the original revision claim.
func (CreateAuthorization) Up(s *schema.Editor) {
	key, blob, suffix := "TEXT", "BLOB", ""
	switch s.Dialect() {
	case "postgres":
		key, blob = `TEXT COLLATE "C"`, "BYTEA"
	case "mysql":
		key, blob, suffix = "VARBINARY(256)", "MEDIUMBLOB", " ENGINE=InnoDB"
	}
	create := func(table, body string) {
		s.SQL(fmt.Sprintf("CREATE TABLE authz_%s (scope_key %s NOT NULL, revision BIGINT NOT NULL, %s)%s", table, key, body, suffix))
	}
	create("revisions", "payload "+blob+" NOT NULL, PRIMARY KEY(scope_key,revision)")
	create("audit_log", "actor "+key+" NOT NULL, changed_at BIGINT NOT NULL, PRIMARY KEY(scope_key,revision)")
	for _, row := range []struct{ table, owner, target string }{
		{"roles", "role_key", ""}, {"permissions", "permission_key", ""},
		{"role_permissions", "role_key", "permission_key"}, {"role_inheritance", "role_key", "parent_key"},
		{"subject_roles", "subject_key", "role_key"},
	} {
		cols, pk := row.owner+" "+key+" NOT NULL", "scope_key,"+row.owner
		if row.target != "" {
			cols += ", " + row.target + " " + key + " NOT NULL, position_index INTEGER NOT NULL"
			pk += "," + row.target
		}
		create(row.table, cols+", end_revision BIGINT, PRIMARY KEY("+pk+",revision)")
	}
}

// Down removes this database's authorization history when this migration is rolled back.
func (CreateAuthorization) Down(s *schema.Editor) {
	for _, table := range []string{"subject_roles", "role_inheritance", "role_permissions", "permissions", "roles", "audit_log", "revisions"} {
		s.DropTable("authz_" + table)
	}
}
