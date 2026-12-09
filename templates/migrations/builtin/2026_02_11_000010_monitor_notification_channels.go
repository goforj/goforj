package migrations

import "github.com/goforj/goforj/schema"

// init includes this migration in its connection stream.
func init() { Migrations.Add(MonitorNotificationChannels{}) }

// MonitorNotificationChannels owns the monitor notification channels migration.
type MonitorNotificationChannels struct{}

// Up applies monitor notification channels.
func (MonitorNotificationChannels) Up(s *schema.Editor) {
	s.AddColumn("monitors", schema.Text("notification_channel_ids").Nullable())
}

// Down reverses monitor notification channels.
func (MonitorNotificationChannels) Down(s *schema.Editor) {
	s.DropColumn("monitors", "notification_channel_ids")
}
