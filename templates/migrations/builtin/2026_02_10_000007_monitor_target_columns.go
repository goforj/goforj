package migrations

import "github.com/goforj/goforj/schema"

// init includes this migration in its connection stream.
func init() { Migrations.Add(MonitorTargetColumns{}) }

// MonitorTargetColumns owns the monitor target columns migration.
type MonitorTargetColumns struct{}

// Up applies monitor target columns.
func (MonitorTargetColumns) Up(s *schema.Editor) {
	s.AddColumn("monitors", schema.Text("target_url").Nullable())
	s.AddColumn("monitors", schema.String("target_record_type", 16).Nullable())
	s.AddColumn("monitors", schema.Text("target_keyword").Nullable())
	s.AddColumn("monitors", schema.Text("target_expected").Nullable())
	s.AddColumn("monitors", schema.String("target_container", 255).Nullable())
	s.AddColumn("monitors", schema.Text("target_docker_host").Nullable())
	s.AddColumn("monitors", schema.String("target_push_token", 255).Nullable())
}

// Down reverses monitor target columns.
func (MonitorTargetColumns) Down(s *schema.Editor) {
	s.DropColumn("monitors", "target_push_token")
	s.DropColumn("monitors", "target_docker_host")
	s.DropColumn("monitors", "target_container")
	s.DropColumn("monitors", "target_expected")
	s.DropColumn("monitors", "target_keyword")
	s.DropColumn("monitors", "target_record_type")
	s.DropColumn("monitors", "target_url")
}
