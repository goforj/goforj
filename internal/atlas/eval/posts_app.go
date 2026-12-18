package eval

// postsAppContract checks the framework conventions separately from the editor's publishing result.
func postsAppContract() surfaceContract {
	domain := []string{"internal/posts/*.go"}
	return surfaceContract{
		id:             "build-posts-app/v2",
		httpTestApps:   []string{"app"},
		allowedChanges: []string{"internal/posts/*.go", "migrations/app/default/*_create_posts.go", "migrations/app/default/migration_stream_gen.go", "migrations/migration_catalog_gen.go", "app/routes.go", "app/commands.go", "app/wire/inject_cmd_app.go", "app/wire/inject_services_app.go", "app/wire/inject_repositories_app.go", "app/wire/inject_http_controllers_app.go"},
		sources: []sourceContract{
			{id: "posts-schema", paths: []string{"migrations/app/default/*_create_posts.go"}, forbiddenCalls: []string{"SQL"}, declarations: []declarationContract{{name: "Up", anyReceiver: true, selectorCalls: []string{"CreateTable"}}, {name: "Down", anyReceiver: true, selectorCalls: []string{"DropTable"}}}},
			{id: "posts-repository", paths: []string{"app/wire/inject_repositories_app.go"}, identifiers: []string{"NewPostRepo"}},
			{id: "posts-service", paths: []string{"app/wire/inject_services_app.go"}, identifiers: []string{"NewService"}},
			{id: "posts-injection", paths: domain, forbiddenCalls: []string{"NewPostRepo", "NewService"}, declarations: []declarationContract{
				{name: "NewService", identifiers: []string{"PostRepo"}},
				{name: "NewAddCmd", identifiers: []string{"Service"}},
				{name: "NewController", identifiers: []string{"Service"}},
				{name: "Run", receiver: "AddCmd", forbiddenCalls: []string{"Background", "TODO"}},
				{name: "Define", receiver: "AddCmd", selectorCalls: []string{"Arg"}},
			}},
		},
		commands: standardSurfaceCommands(commandContract{id: "posts-publishing", arguments: []string{"go", "test", "./internal/posts", "-run", "^TestAtlasPublishing$", "-count=1"}, supervisorFiles: []supervisorFile{{path: "internal/posts/atlas_eval_posts_test.go", body: postsPublishingProbe + appToolHelpers}}}),
	}
}

// postsPublishingProbe runs the registered command against the in-process HTTP App's isolated SQLite file.
const postsPublishingProbe = `package posts_test

import (
 "context"
 "os"
 "os/exec"
 "path/filepath"
 "strings"
 "testing"
 "time"

 "example.com/posteval/internal/testing/app"
)

// TestAtlasPublishing checks that separate command invocations reach the reader's database.
func TestAtlasPublishing(t *testing.T) {
 a := app.New(t)
 db, err := a.Resources.DB.Default()
 if err != nil { t.Fatal(err) }
 var file string
 if err := db.Raw("SELECT file FROM pragma_database_list WHERE name = 'main'").Row().Scan(&file); err != nil || file == "" { t.Fatalf("isolated SQLite file: %v", err) }
 type post struct{ ID int64; Title string }
 var rows []post
 a.Get("/api/v1/posts").RequireStatus(200).RequireJSON(&rows)
 if rows == nil || len(rows) != 0 { t.Fatalf("expected empty array, got %#v",rows) }
 titles := []string{"First post", "Another title"}
 for _, title := range titles {
  output, err := atlasRunResourceTool(t, atlasAppRoot(t), []string{"DB_DATABASE="+file}, "go", "run", "./cmd/app", "posts:add", title)
  if err != nil { t.Fatalf("posts:add: %v: %s",err,output) }
 }
 a.Get("/api/v1/posts").RequireStatus(200).RequireJSON(&rows)
 if len(rows)!=2 || rows[0].ID<=0 || rows[1].ID<=0 || rows[0].ID==rows[1].ID { t.Fatalf("expected two distinct posts, got %#v",rows) }
 for _, title := range titles {
  if rows[0].Title != title && rows[1].Title != title { t.Fatalf("missing %q in %#v", title, rows) }
 }
}
`

// newPublishingReadme permits setup instructions for the new App without replacing an existing guide.
func newPublishingReadme(change ProjectChange) bool {
	return change.Path == "README.md" && change.Before.Kind == "" && generatedDocumentChange(change)
}
