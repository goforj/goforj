package migrations

import "github.com/goforj/goforj/schema"

// init includes this migration in its connection stream.
func init() { Migrations.Add(MonitorChecksTable{}) }

// MonitorChecksTable owns the monitor checks table migration.
type MonitorChecksTable struct{}

// Up applies monitor checks table.
func (MonitorChecksTable) Up(s *schema.Editor) {
	s.CreateTable("monitor_checks",
		schema.ID("id"),
		schema.BigInteger("monitor_id"),
		schema.DateTime("checked_at").CurrentTimestamp(),
		schema.String("status", 32),
		schema.Integer("status_code").Nullable(),
		schema.Integer("duration_ms").Nullable(),
		schema.Text("error_message").Nullable(),
	)
	s.SQL("CREATE INDEX idx_monitor_checks_monitor_id_checked_at ON monitor_checks (monitor_id, checked_at DESC, id DESC)")
	s.SQL("CREATE INDEX idx_monitor_checks_checked_at ON monitor_checks (checked_at DESC, id DESC)")
	s.SQL("CREATE INDEX idx_monitor_checks_monitor_id_status_checked_at ON monitor_checks (monitor_id, status, checked_at DESC, id DESC)")
}

// Down reverses monitor checks table.
func (MonitorChecksTable) Down(s *schema.Editor) {
	s.DropTable("monitor_checks")
}
