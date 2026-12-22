package migrations

import "goforj.dev/schema"

// init registers the additive upgrade after the original session migration.
func init() { Migrations.Add(BrowserSessions{}) }

// BrowserSessions adds the native library's session fields without replacing existing rows.
type BrowserSessions struct{}

// Up allows existing sessions to retain their original deadlines.
func (BrowserSessions) Up(s *schema.Editor) {
	s.AddColumn("auth_sessions", schema.Timestamp("browser_refresh_expires_at").Nullable())
	s.AddColumn("auth_sessions", schema.String("browser_refresh_token_hash", 255).Default(""))
	s.AddColumn("auth_sessions", schema.String("previous_refresh_token_hash", 255).Default(""))
	s.AddColumn("auth_sessions", schema.Timestamp("previous_refresh_valid_until").Nullable())
	s.AddColumn("auth_sessions", schema.String("previous_refresh_user_agent", 255).Default(""))
	s.AddColumn("auth_sessions", schema.String("previous_refresh_ip_address", 191).Default(""))
	s.AddColumn("auth_sessions", schema.Timestamp("absolute_expires_at").Nullable())
	s.AddColumn("auth_sessions", schema.BigInteger("idle_timeout_ns").Default(0))
}

// Down preserves the original session fields for older readers.
func (BrowserSessions) Down(s *schema.Editor) {
	for _, col := range []string{
		"idle_timeout_ns", "absolute_expires_at", "previous_refresh_ip_address", "previous_refresh_user_agent",
		"previous_refresh_valid_until", "previous_refresh_token_hash", "browser_refresh_token_hash", "browser_refresh_expires_at",
	} {
		s.DropColumn("auth_sessions", col)
	}
}
