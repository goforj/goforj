package migrations

import "github.com/goforj/goforj/schema"

// init includes this migration in its connection stream.
func init() { Migrations.Add(MonitorAlertPolicyColumns{}) }

// MonitorAlertPolicyColumns owns the monitor alert policy columns migration.
type MonitorAlertPolicyColumns struct{}

// Up applies monitor alert policy columns.
func (MonitorAlertPolicyColumns) Up(s *schema.Editor) {
	s.AddColumn("monitors", schema.Integer("down_confirm_attempts").Default(1))
	s.AddColumn("monitors", schema.Integer("recovery_confirm_attempts").Default(1))
	s.AddColumn("monitors", schema.Integer("resend_interval_checks").Default(0))
}

// Down reverses monitor alert policy columns.
func (MonitorAlertPolicyColumns) Down(s *schema.Editor) {
	s.DropColumn("monitors", "resend_interval_checks")
	s.DropColumn("monitors", "recovery_confirm_attempts")
	s.DropColumn("monitors", "down_confirm_attempts")
}
