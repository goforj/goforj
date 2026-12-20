package migrations

import "goforj.dev/schema"

// init registers the upgrade after both recovery tables exist.
func init() { Migrations.Add(BindAuthGrants{}) }

// BindAuthGrants ties new links to the address and credentials at issuance.
type BindAuthGrants struct{}

// Up retires older links because the original account state cannot be reconstructed.
func (BindAuthGrants) Up(s *schema.Editor) {
	s.AddColumn("auth_password_resets", schema.String("issued_email", 255).Default(""))
	s.AddColumn("auth_password_resets", schema.String("credential_fingerprint", 64).Default(""))
	s.AddColumn("auth_email_verifications", schema.String("issued_email", 255).Default(""))
	// The schema editor cannot express a conditional update of existing records.
	s.SQL("UPDATE auth_password_resets SET used_at = CURRENT_TIMESTAMP, updated_at = CURRENT_TIMESTAMP WHERE used_at IS NULL AND (issued_email = '' OR credential_fingerprint = '')")
	s.SQL("UPDATE auth_email_verifications SET used_at = CURRENT_TIMESTAMP, updated_at = CURRENT_TIMESTAMP WHERE used_at IS NULL AND issued_email = ''")
}

// Down retires outstanding links before removing the checks they depend on.
func (BindAuthGrants) Down(s *schema.Editor) {
	// The schema editor cannot mark unused links as consumed.
	s.SQL("UPDATE auth_password_resets SET used_at = CURRENT_TIMESTAMP WHERE used_at IS NULL")
	s.SQL("UPDATE auth_email_verifications SET used_at = CURRENT_TIMESTAMP WHERE used_at IS NULL")
	s.DropColumn("auth_email_verifications", "issued_email")
	s.DropColumn("auth_password_resets", "credential_fingerprint")
	s.DropColumn("auth_password_resets", "issued_email")
}
