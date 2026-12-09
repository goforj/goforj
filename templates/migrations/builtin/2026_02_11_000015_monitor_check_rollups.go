package migrations

import "github.com/goforj/goforj/schema"

// MonitorCheckRollups owns the monitor check rollups migration.
type MonitorCheckRollups struct{}

// Up applies monitor check rollups.
func (MonitorCheckRollups) Up(s *schema.Editor) {
	s.CreateTable("monitor_check_rollups",
		schema.ID("id"),
		schema.BigInteger("monitor_id"),
		schema.String("resolution", 16),
		schema.Timestamp("bucket_start"),
		schema.BigInteger("sample_count").Default(0),
		schema.BigInteger("up_count").Default(0),
		schema.BigInteger("down_count").Default(0),
		schema.BigInteger("avg_duration_ms").Default(0),
		schema.Timestamp("first_checked_at"),
		schema.Timestamp("last_checked_at"),
		schema.Timestamp("created_at").CurrentTimestamp(),
		schema.Timestamp("updated_at").CurrentTimestamp(),
	)
	if s.Dialect() == "mysql" {
		s.SQL("ALTER TABLE monitor_check_rollups MODIFY updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP")
	}
	s.UniqueIndex("monitor_check_rollups", "uq_monitor_check_rollups_bucket", "monitor_id", "resolution", "bucket_start")
	s.Index("monitor_check_rollups", "idx_monitor_check_rollups_bucket_start", "bucket_start")
	s.Index("monitor_check_rollups", "idx_monitor_check_rollups_resolution_bucket", "resolution", "bucket_start")
}

// Down reverses monitor check rollups.
func (MonitorCheckRollups) Down(s *schema.Editor) {
	s.DropTable("monitor_check_rollups")
}
