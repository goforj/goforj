package migrations

import "github.com/goforj/goforj/schema"

// init includes this migration in its connection stream.
func init() { Migrations.Add(UniqueOpenIncident{}) }

// UniqueOpenIncident permits only one unresolved incident for a monitor.
type UniqueOpenIncident struct{}

// Up enforces uniqueness while retaining resolved incident history.
func (UniqueOpenIncident) Up(s *schema.Editor) {
	if s.Dialect() == "mysql" {
		s.SQL(`ALTER TABLE incidents ADD COLUMN open_incident_guard TINYINT GENERATED ALWAYS AS (CASE WHEN resolved_at IS NULL THEN 1 ELSE NULL END) VIRTUAL, ADD UNIQUE KEY idx_incidents_monitor_open_unique (monitor_id, open_incident_guard)`)
		return
	}
	s.SQL(`CREATE UNIQUE INDEX idx_incidents_monitor_open_unique ON incidents (monitor_id) WHERE resolved_at IS NULL`)
}

// Down removes the guard and its index.
func (UniqueOpenIncident) Down(s *schema.Editor) {
	s.DropIndex("incidents", "idx_incidents_monitor_open_unique")
	if s.Dialect() == "mysql" {
		s.DropColumn("incidents", "open_incident_guard")
	}
}
