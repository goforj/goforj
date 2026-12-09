package migrations

import "github.com/goforj/goforj/schema"

// init includes this migration in its connection stream.
func init() { Migrations.Add(MonitorsTable{}) }

// MonitorsTable owns the monitors table migration.
type MonitorsTable struct{}

// Up applies monitors table.
func (MonitorsTable) Up(s *schema.Editor) {
	s.CreateTable("monitors",
		schema.ID("id"),
		schema.String("name", 255),
		schema.String("monitor_type", 64),
		schema.Text("target"),
		schema.Integer("interval_seconds").Default(60),
		schema.Integer("timeout_ms").Default(5000),
		schema.Integer("retry_attempts").Default(2),
		schema.Integer("retry_backoff_ms").Default(250),
		schema.Integer("schedule_jitter_ms").Default(150),
		schema.Integer("dns_tls_failure_streak").Default(0),
		schema.Integer("failure_streak").Default(0),
		schema.DateTime("circuit_open_until").Nullable(),
		schema.String("circuit_reason", 255).Nullable(),
		schema.Boolean("enabled").Default(true),
		schema.DateTime("created_at").CurrentTimestamp(),
		schema.DateTime("updated_at").CurrentTimestamp(),
	)
	if s.Dialect() == "mysql" {
		// MySQL needs a bounded key for a TEXT target. Hash the full target so distinct URLs can share a long prefix.
		s.SQL("ALTER TABLE monitors ADD COLUMN target_digest BINARY(32) GENERATED ALWAYS AS (UNHEX(SHA2(target, 256))) STORED, ADD UNIQUE KEY idx_monitors_type_target_unique (monitor_type, target_digest)")
	} else {
		s.UniqueIndex("monitors", "idx_monitors_type_target_unique", "monitor_type", "target")
	}
}

// Down reverses monitors table.
func (MonitorsTable) Down(s *schema.Editor) {
	s.DropTable("monitors")
}
