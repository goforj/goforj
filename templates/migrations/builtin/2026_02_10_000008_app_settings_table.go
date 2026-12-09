package migrations

import "github.com/goforj/goforj/schema"

// init includes this migration in its connection stream.
func init() { Migrations.Add(AppSettingsTable{}) }

// AppSettingsTable owns the app settings table migration.
type AppSettingsTable struct{}

// Up applies app settings table.
func (AppSettingsTable) Up(s *schema.Editor) {
	s.CreateTable("app_settings",
		schema.ID("id"),
		schema.String("key_name", 191),
		schema.Text("value"),
		schema.Timestamp("created_at").CurrentTimestamp(),
		schema.Timestamp("updated_at").CurrentTimestamp(),
	)
	if s.Dialect() == "mysql" {
		s.SQL("ALTER TABLE app_settings MODIFY updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP")
	}
	s.UniqueIndex("app_settings", "idx_app_settings_key_name_unique", "key_name")
	insert := `INSERT INTO app_settings (key_name, value)
VALUES ('favicon_cache_ttl_seconds', '604800')`
	if s.Dialect() == "mysql" {
		s.SQL("INSERT IGNORE" + insert[len("INSERT"):])
	} else {
		s.SQL(insert + " ON CONFLICT DO NOTHING")
	}
}

// Down reverses app settings table.
func (AppSettingsTable) Down(s *schema.Editor) {
	s.DropTable("app_settings")
}
