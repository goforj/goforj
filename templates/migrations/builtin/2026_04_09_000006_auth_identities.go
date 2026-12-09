package migrations

import "github.com/goforj/goforj/schema"

// init includes this migration in its connection stream.
func init() { Migrations.Add(CreateAuthIdentities{}) }

// CreateAuthIdentities owns the initial auth_identities schema.
type CreateAuthIdentities struct{}

// Up creates auth_identities and its lookup indexes.
func (CreateAuthIdentities) Up(s *schema.Editor) {
	providerAvatarURL := schema.Text("provider_avatar_url")
	if s.Dialect() == "mysql" {
		providerAvatarURL = schema.String("provider_avatar_url", 2048)
	}
	s.CreateTable("auth_identities",
		schema.ID("id"),
		schema.ForeignID("user_id").References("users", "id").CascadeOnDelete(),
		schema.String("provider", 64),
		schema.String("provider_subject", 191),
		schema.String("provider_email", 191).Default(""),
		schema.Boolean("provider_email_verified").Default(false),
		schema.String("provider_username", 191).Default(""),
		schema.String("provider_display_name", 191).Default(""),
		providerAvatarURL.Default(""),
		schema.Timestamp("last_login_at").Nullable(),
		schema.Timestamp("created_at").CurrentTimestamp(),
		schema.Timestamp("updated_at").CurrentTimestamp(),
	)
	s.UniqueIndex("auth_identities", "idx_auth_identities_provider_subject", "provider", "provider_subject")
	s.Index("auth_identities", "idx_auth_identities_user_id", "user_id")
	if s.Dialect() == "mysql" {
		s.SQL("ALTER TABLE auth_identities MODIFY updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP")
	}
}

// Down removes auth_identities.
func (CreateAuthIdentities) Down(s *schema.Editor) {
	s.DropTable("auth_identities")
}
