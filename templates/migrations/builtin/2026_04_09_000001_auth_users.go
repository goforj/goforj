package migrations

import "github.com/goforj/goforj/schema"

// init includes this migration in its connection stream.
func init() { Migrations.Add(CreateUsers{}) }

// CreateUsers owns the initial users schema.
type CreateUsers struct{}

// Up creates users and its lookup indexes.
func (CreateUsers) Up(s *schema.Editor) {
	avatarURL := schema.Text("avatar_url")
	if s.Dialect() == "mysql" {
		avatarURL = schema.String("avatar_url", 2048)
	}
	s.CreateTable("users",
		schema.ID("id"),
		schema.String("username", 191).Unique(),
		schema.String("email", 191).Unique(),
		schema.String("display_name", 191).Default(""),
		avatarURL.Default(""),
		schema.String("password_hash", 255),
		schema.Boolean("active").Default(true),
		schema.Integer("failed_login_attempts").Default(0),
		schema.Timestamp("email_verified_at").Nullable(),
		schema.Timestamp("last_login_at").Nullable(),
		schema.Timestamp("last_seen_at").Nullable(),
		schema.Timestamp("locked_until").Nullable(),
		schema.String("timezone", 128).Default(""),
		schema.String("locale", 64).Default(""),
		schema.Timestamp("created_at").CurrentTimestamp(),
		schema.Timestamp("updated_at").CurrentTimestamp(),
	)
	if s.Dialect() == "mysql" {
		s.SQL("ALTER TABLE users MODIFY updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP")
	}
}

// Down removes users.
func (CreateUsers) Down(s *schema.Editor) {
	s.DropTable("users")
}
