package migrations

import "github.com/goforj/goforj/schema"

// init includes this migration in its connection stream.
func init() { Migrations.Add(CreateAuthPasswordResets{}) }

// CreateAuthPasswordResets owns the initial auth_password_resets schema.
type CreateAuthPasswordResets struct{}

// Up creates auth_password_resets and its lookup indexes.
func (CreateAuthPasswordResets) Up(s *schema.Editor) {
	s.CreateTable("auth_password_resets",
		schema.ID("id"),
		schema.ForeignID("user_id").References("users", "id").CascadeOnDelete(),
		schema.String("token_hash", 255).Unique(),
		schema.Timestamp("expires_at"),
		schema.Timestamp("used_at").Nullable(),
		schema.String("user_agent", 255).Default(""),
		schema.String("ip_address", 191).Default(""),
		schema.Timestamp("created_at").CurrentTimestamp(),
		schema.Timestamp("updated_at").CurrentTimestamp(),
	)
	s.Index("auth_password_resets", "idx_auth_password_resets_user_id", "user_id")
	s.Index("auth_password_resets", "idx_auth_password_resets_expires_at", "expires_at")
	if s.Dialect() == "mysql" {
		s.SQL("ALTER TABLE auth_password_resets MODIFY updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP")
	}
}

// Down removes auth_password_resets.
func (CreateAuthPasswordResets) Down(s *schema.Editor) {
	s.DropTable("auth_password_resets")
}
