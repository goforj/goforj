package migrations

import "github.com/goforj/goforj/schema"

// init includes this migration in its connection stream.
func init() { Migrations.Add(MonitorMaintenanceWindows{}) }

// MonitorMaintenanceWindows owns the monitor maintenance windows migration.
type MonitorMaintenanceWindows struct{}

// Up applies monitor maintenance windows.
func (MonitorMaintenanceWindows) Up(s *schema.Editor) {
	s.AddColumn("monitors", schema.DateTime("maintenance_starts_at").Nullable())
	s.AddColumn("monitors", schema.DateTime("maintenance_ends_at").Nullable())
}

// Down reverses monitor maintenance windows.
func (MonitorMaintenanceWindows) Down(s *schema.Editor) {
	s.DropColumn("monitors", "maintenance_ends_at")
	s.DropColumn("monitors", "maintenance_starts_at")
}
