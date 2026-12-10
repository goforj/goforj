package migrations

import "github.com/goforj/goforj/schema"

// init includes this migration in its connection stream.
func init() { Migrations.Add(CreateAuthLoginAttempts{}) }

// CreateAuthLoginAttempts owns the initial auth_login_attempts schema.
type CreateAuthLoginAttempts struct{}

// Up creates auth_login_attempts and its lookup indexes.
func (CreateAuthLoginAttempts) Up(s *schema.Editor) {
	s.CreateTable("auth_login_attempts",
		schema.ID("id"),
		schema.String("scope", 64),
		schema.String("identifier", 191),
		schema.String("ip_address", 191).Default(""),
		schema.Integer("failed_attempts").Default(0),
		schema.Timestamp("first_failed_at"),
		schema.Timestamp("last_failed_at"),
		schema.Timestamp("blocked_until").Nullable(),
		schema.Timestamp("created_at").CurrentTimestamp(),
		schema.Timestamp("updated_at").CurrentTimestamp(),
	)
	s.UniqueIndex("auth_login_attempts", "idx_auth_login_attempts_scope_identifier_ip", "scope", "identifier", "ip_address")
	s.Index("auth_login_attempts", "idx_auth_login_attempts_blocked_until", "blocked_until")
	if s.Dialect() == "mysql" {
		s.SQL("ALTER TABLE auth_login_attempts MODIFY updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP")
	}
}

// Down removes auth_login_attempts.
func (CreateAuthLoginAttempts) Down(s *schema.Editor) {
	s.DropTable("auth_login_attempts")
}
