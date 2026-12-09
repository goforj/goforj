package migrations

import "github.com/goforj/goforj/schema"

// init includes this migration in its connection stream.
func init() { Migrations.Add(AlertDispatchEvents{}) }

// AlertDispatchEvents owns the alert dispatch events migration.
type AlertDispatchEvents struct{}

// Up applies alert dispatch events.
func (AlertDispatchEvents) Up(s *schema.Editor) {
	s.CreateTable("alert_dispatch_events",
		schema.ID("id"),
		schema.Timestamp("created_at").CurrentTimestamp(),
		schema.Timestamp("checked_at").CurrentTimestamp(),
		schema.String("event", 64),
		schema.BigInteger("monitor_id"),
		schema.String("monitor_name", 191),
		schema.String("monitor_type", 64),
		schema.Text("target"),
		schema.String("status", 32),
		schema.String("incident_id", 191).Nullable(),
		schema.Text("summary").Nullable(),
		schema.BigInteger("channel_id").Default(0),
		schema.String("channel_name", 191).Default(""),
		schema.String("provider", 64).Default(""),
		schema.String("delivery", 32),
		schema.Text("error_message").Nullable(),
	)
	s.Index("alert_dispatch_events", "idx_alert_dispatch_events_created_at", "created_at")
	s.Index("alert_dispatch_events", "idx_alert_dispatch_events_monitor_created", "monitor_id", "created_at")
	s.Index("alert_dispatch_events", "idx_alert_dispatch_events_delivery_created", "delivery", "created_at")
}

// Down reverses alert dispatch events.
func (AlertDispatchEvents) Down(s *schema.Editor) {
	s.DropTable("alert_dispatch_events")
}
