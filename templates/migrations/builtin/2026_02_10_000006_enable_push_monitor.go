package migrations

import "github.com/goforj/goforj/schema"

// init includes this migration in its connection stream.
func init() { Migrations.Add(EnablePushMonitor{}) }

// EnablePushMonitor owns the enable push monitor migration.
type EnablePushMonitor struct{}

// Up applies enable push monitor.
func (EnablePushMonitor) Up(s *schema.Editor) {
	s.SQL(`UPDATE monitors
SET enabled = TRUE, updated_at = CURRENT_TIMESTAMP
WHERE name = 'Push Monitor'`)
	s.SQL(`DELETE FROM monitor_checks
WHERE monitor_id = (SELECT id FROM monitors WHERE name = 'Push Monitor')
  AND error_message = 'stable-default'
  AND status = 'paused'`)
}

// Down reverses enable push monitor.
func (EnablePushMonitor) Down(s *schema.Editor) {
	s.SQL(`UPDATE monitors
SET enabled = FALSE, updated_at = CURRENT_TIMESTAMP
WHERE name = 'Push Monitor'`)
	s.SQL(`INSERT INTO monitor_checks (monitor_id, checked_at, status, status_code, duration_ms, error_message)
SELECT
  m.id,
  CURRENT_TIMESTAMP,
  'paused',
  0,
  0,
  'stable-default'
FROM monitors m
WHERE m.name = 'Push Monitor'`)
}
