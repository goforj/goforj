package migrations

import "github.com/goforj/goforj/schema"

// init includes this migration in its connection stream.
func init() { Migrations.Add(NotificationChannelUniqueness{}) }

// NotificationChannelUniqueness owns the notification channel uniqueness migration.
type NotificationChannelUniqueness struct{}

// Up applies notification channel uniqueness.
func (NotificationChannelUniqueness) Up(s *schema.Editor) {
	s.UniqueIndex("notification_channels", "idx_notification_channels_provider_name_unique", "provider", "name")
}

// Down reverses notification channel uniqueness.
func (NotificationChannelUniqueness) Down(s *schema.Editor) {
	s.DropIndex("notification_channels", "idx_notification_channels_provider_name_unique")
}
