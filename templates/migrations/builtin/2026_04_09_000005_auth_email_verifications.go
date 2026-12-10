package migrations

import "github.com/goforj/goforj/schema"

// init includes this migration in its connection stream.
func init() { Migrations.Add(CreateAuthEmailVerifications{}) }

// CreateAuthEmailVerifications owns the initial auth_email_verifications schema.
type CreateAuthEmailVerifications struct{}

// Up creates auth_email_verifications and its lookup indexes.
func (CreateAuthEmailVerifications) Up(s *schema.Editor) {
	s.CreateTable("auth_email_verifications",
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
	s.Index("auth_email_verifications", "idx_auth_email_verifications_user_id", "user_id")
	s.Index("auth_email_verifications", "idx_auth_email_verifications_expires_at", "expires_at")
	if s.Dialect() == "mysql" {
		s.SQL("ALTER TABLE auth_email_verifications MODIFY updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP")
	}
}

// Down removes auth_email_verifications.
func (CreateAuthEmailVerifications) Down(s *schema.Editor) {
	s.DropTable("auth_email_verifications")
}
