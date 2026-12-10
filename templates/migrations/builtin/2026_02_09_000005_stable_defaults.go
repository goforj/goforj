package migrations

import "github.com/goforj/goforj/schema"

// init includes this migration in its connection stream.
func init() { Migrations.Add(StableDefaults{}) }

// StableDefaults owns the stable defaults migration.
type StableDefaults struct{}

// Up applies stable defaults.
func (StableDefaults) Up(s *schema.Editor) {
	s.SQL(`UPDATE monitors
SET target = 'wss://echo.websocket.org', enabled = TRUE, updated_at = CURRENT_TIMESTAMP
WHERE name = 'WebSocket Echo'`)
	s.SQL(`UPDATE monitors
SET enabled = TRUE, updated_at = CURRENT_TIMESTAMP
WHERE name = 'Push Monitor'`)
	s.SQL(`DELETE FROM monitor_checks
WHERE monitor_id = (SELECT id FROM monitors WHERE name = 'WebSocket Echo')
  AND error_message = 'stable-default'
  AND status = 'paused'`)
	s.SQL(`DELETE FROM monitor_checks
WHERE monitor_id = (SELECT id FROM monitors WHERE name = 'Push Monitor')
  AND error_message = 'stable-default'
  AND status = 'paused'`)
}

// Down reverses stable defaults.
func (StableDefaults) Down(s *schema.Editor) {
	s.SQL(`DELETE FROM monitor_checks
WHERE monitor_id = (SELECT id FROM monitors WHERE name = 'Push Monitor')
  AND error_message = 'stable-default'
  AND status = 'paused'`)
	s.SQL(`UPDATE monitors
SET enabled = TRUE, updated_at = CURRENT_TIMESTAMP
WHERE name = 'Push Monitor'`)
}
