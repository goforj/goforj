package migrations

import "github.com/goforj/goforj/schema"

// init includes this migration in its connection stream.
func init() { Migrations.Add(IncidentsTable{}) }

// IncidentsTable owns the incidents table migration.
type IncidentsTable struct{}

// Up applies incidents table.
func (IncidentsTable) Up(s *schema.Editor) {
	s.CreateTable("incidents",
		schema.String("id", 191).PrimaryKey(),
		schema.BigInteger("monitor_id"),
		schema.DateTime("opened_at").CurrentTimestamp(),
		schema.DateTime("resolved_at").Nullable(),
		schema.Text("summary"),
	)
	s.SQL("CREATE INDEX idx_incidents_monitor_id_opened_at ON incidents (monitor_id, opened_at DESC)")
	s.Index("incidents", "idx_incidents_open", "resolved_at")
}

// Down reverses incidents table.
func (IncidentsTable) Down(s *schema.Editor) {
	s.DropTable("incidents")
}
