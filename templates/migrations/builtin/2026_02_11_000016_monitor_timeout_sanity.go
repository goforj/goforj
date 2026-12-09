package migrations

import "github.com/goforj/goforj/schema"

// init includes this migration in its connection stream.
func init() { Migrations.Add(MonitorTimeoutSanity{}) }

// MonitorTimeoutSanity owns the monitor timeout sanity migration.
type MonitorTimeoutSanity struct{}

// Up applies monitor timeout sanity.
func (MonitorTimeoutSanity) Up(s *schema.Editor) {
	s.SQL(`UPDATE monitors
SET timeout_ms = 5000
WHERE timeout_ms IS NULL
   OR timeout_ms < 250
   OR timeout_ms > 60000`)
}

// Down reverses monitor timeout sanity.
func (MonitorTimeoutSanity) Down(s *schema.Editor) {
	// The previous timeout values cannot be reconstructed after normalization.
	s.Noop()
}
