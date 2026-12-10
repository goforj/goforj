package migrations

import "github.com/goforj/goforj/schema"

// init includes this migration in its connection stream.
func init() { Migrations.Add(CreateAuthSessions{}) }

// CreateAuthSessions owns the initial auth_sessions schema.
type CreateAuthSessions struct{}

// Up creates auth_sessions and its lookup indexes.
func (CreateAuthSessions) Up(s *schema.Editor) {
	s.CreateTable("auth_sessions",
		schema.String("id", 191).PrimaryKey(),
		schema.ForeignID("user_id").References("users", "id").CascadeOnDelete(),
		schema.String("refresh_token_hash", 255),
		schema.Timestamp("refresh_rotated_at").Nullable(),
		schema.Timestamp("expires_at"),
		schema.Timestamp("revoked_at").Nullable(),
		schema.Timestamp("last_seen_at").Nullable(),
		schema.String("user_agent", 255).Default(""),
		schema.String("ip_address", 191).Default(""),
		schema.Timestamp("created_at").CurrentTimestamp(),
		schema.Timestamp("updated_at").CurrentTimestamp(),
	)
	s.Index("auth_sessions", "idx_auth_sessions_user_id", "user_id")
	s.Index("auth_sessions", "idx_auth_sessions_expires_at", "expires_at")
	if s.Dialect() == "mysql" {
		s.SQL("ALTER TABLE auth_sessions MODIFY updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP")
	}
}

// Down removes auth_sessions.
func (CreateAuthSessions) Down(s *schema.Editor) {
	s.DropTable("auth_sessions")
}
