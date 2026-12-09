package migrations

import "github.com/goforj/goforj/schema"

// init includes this migration in its connection stream.
func init() { Migrations.Add(CreateAuthOauthStates{}) }

// CreateAuthOauthStates owns the initial auth_oauth_states schema.
type CreateAuthOauthStates struct{}

// Up creates auth_oauth_states and its lookup indexes.
func (CreateAuthOauthStates) Up(s *schema.Editor) {
	redirectTo := schema.Text("redirect_to")
	if s.Dialect() == "mysql" {
		redirectTo = schema.String("redirect_to", 2048)
	}
	s.CreateTable("auth_oauth_states",
		schema.ID("id"),
		schema.String("provider", 64),
		schema.String("state", 191).Unique(),
		schema.String("code_verifier", 255),
		schema.String("nonce", 191).Default(""),
		schema.ForeignID("link_user_id").References("users", "id").CascadeOnDelete().Nullable(),
		redirectTo.Default(""),
		schema.Timestamp("expires_at"),
		schema.Timestamp("used_at").Nullable(),
		schema.Timestamp("created_at").CurrentTimestamp(),
		schema.Timestamp("updated_at").CurrentTimestamp(),
	)
	s.Index("auth_oauth_states", "idx_auth_oauth_states_provider_state", "provider", "state")
	s.Index("auth_oauth_states", "idx_auth_oauth_states_expires_at", "expires_at")
	if s.Dialect() == "mysql" {
		s.SQL("ALTER TABLE auth_oauth_states MODIFY updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP")
	}
}

// Down removes auth_oauth_states.
func (CreateAuthOauthStates) Down(s *schema.Editor) {
	s.DropTable("auth_oauth_states")
}
