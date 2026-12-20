package migrations

import "goforj.dev/schema"

// init places browser bindings after the generated state table.
func init() { Migrations.Add(OAuthBindings{}) }

// OAuthBindings ties pending callbacks to the initiating browser and app.
type OAuthBindings struct{}

// Up retires pending states that predate browser binding.
func (OAuthBindings) Up(s *schema.Editor) {
	s.AddColumn("auth_oauth_states", schema.String("browser_binding_hash", 64).Default(""))
	s.AddColumn("auth_oauth_states", schema.String("app_id", 191).Default(""))
	s.AddColumn("auth_oauth_states", schema.String("callback_uri", 2048).Default(""))
	s.AddColumn("auth_oauth_states", schema.String("link_session_id", 191).Default(""))
	s.SQL("UPDATE auth_oauth_states SET used_at = CURRENT_TIMESTAMP, updated_at = CURRENT_TIMESTAMP WHERE used_at IS NULL")
}

// Down invalidates outstanding callbacks before removing binding data.
func (OAuthBindings) Down(s *schema.Editor) {
	s.SQL("UPDATE auth_oauth_states SET used_at = CURRENT_TIMESTAMP, updated_at = CURRENT_TIMESTAMP WHERE used_at IS NULL")
	for _, name := range []string{"link_session_id", "callback_uri", "app_id", "browser_binding_hash"} {
		s.DropColumn("auth_oauth_states", name)
	}
}
