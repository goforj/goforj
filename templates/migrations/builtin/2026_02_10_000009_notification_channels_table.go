package migrations

import "github.com/goforj/goforj/schema"

// init includes this migration in its connection stream.
func init() { Migrations.Add(NotificationChannelsTable{}) }

// NotificationChannelsTable owns the notification channels table migration.
type NotificationChannelsTable struct{}

// Up applies notification channels table.
func (NotificationChannelsTable) Up(s *schema.Editor) {
	s.CreateTable("notification_channels",
		schema.ID("id"),
		schema.String("name", 191),
		schema.String("provider", 64),
		schema.Boolean("is_enabled").Default(true),
		schema.Text("config_json"),
		schema.Text("secret_enc").Nullable(),
		schema.Timestamp("created_at").CurrentTimestamp(),
		schema.Timestamp("updated_at").CurrentTimestamp(),
	)
	if s.Dialect() == "mysql" {
		s.SQL("ALTER TABLE notification_channels MODIFY updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP")
	}
	s.Index("notification_channels", "idx_notification_channels_provider", "provider")
	s.Index("notification_channels", "idx_notification_channels_enabled", "is_enabled")
}

// Down reverses notification channels table.
func (NotificationChannelsTable) Down(s *schema.Editor) {
	s.DropTable("notification_channels")
}
