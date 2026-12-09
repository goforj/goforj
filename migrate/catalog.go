package migrate

import (
	"fmt"
	"github.com/goforj/goforj/schema"
	"github.com/goforj/str/v2"
	"sort"
)

// Change binds a compiled Go migration to its App, connection and history name.
type Change struct {
	app, connection, name, path string
	migration                   schema.Migration
}

// Catalog contains the migrations compiled into a Project.
type Catalog []Change

// Typed registers a Go migration under the stable name recorded in database history.
func Typed(app, connection, name, path string, migration schema.Migration) Change {
	return Change{normalizeAppName(app), normalizeConnectionName(connection), name, path, migration}
}

// Select orders the changes in a stream and rejects duplicate history names.
func (catalog Catalog) Select(stream Stream) ([]Change, error) {
	app, conn := normalizeAppName(stream.App), normalizeConnectionName(stream.Connection)
	var selected []Change
	names := map[string]bool{}
	for _, change := range catalog {
		if change.app != app || change.connection != conn {
			continue
		}
		if names[change.name] {
			return nil, fmt.Errorf("duplicate migration %s in %s/%s", change.name, app, conn)
		}
		names[change.name] = true
		selected = append(selected, change)
	}
	sort.Slice(selected, func(i, j int) bool { return selected[i].name < selected[j].name })
	return selected, nil
}

// normalizeAppName returns the app name used for migration ownership.
func normalizeAppName(value string) string {
	name := str.Of(value).Trim().ToLower()
	if name.IsEmpty() {
		return "app"
	}
	return name.String()
}

// normalizeConnectionName returns a trimmed, lowercase connection name.
func normalizeConnectionName(value string) string {
	name := str.Of(value).Trim().ToLower()
	if name.IsEmpty() {
		return "default"
	}
	return name.String()
}

// databaseConnectionName maps app-scoped migration connections onto the generated flat database registry.
func databaseConnectionName(app, connection string) string {
	app = normalizeAppName(app)
	connection = normalizeConnectionName(connection)
	if app == "app" {
		return connection
	}
	if connection == "default" {
		return str.Of(app).Snake().String()
	}
	return str.Of(app + "_" + connection).Snake().String()
}

// Stream selects an App and its resolved database connection.
type Stream struct {
	App                string
	Connection         string
	DatabaseConnection string
}

// knownMigrationStreams derives app/connection streams from the registered migration files.
func (catalog Catalog) knownMigrationStreams() []Stream {
	seen := map[string]Stream{}
	for _, m := range catalog {
		stream := Stream{
			App:                normalizeAppName(m.app),
			Connection:         normalizeConnectionName(m.connection),
			DatabaseConnection: databaseConnectionName(m.app, m.connection),
		}
		seen[stream.App+"/"+stream.Connection] = stream
	}

	streams := make([]Stream, 0, len(seen))
	for _, stream := range seen {
		streams = append(streams, stream)
	}
	sort.Slice(streams, func(i, j int) bool {
		if streams[i].App != streams[j].App {
			if streams[i].App == "app" {
				return true
			}
			if streams[j].App == "app" {
				return false
			}
			return streams[i].App < streams[j].App
		}
		if streams[i].Connection == "default" {
			return true
		}
		if streams[j].Connection == "default" {
			return false
		}
		return streams[i].Connection < streams[j].Connection
	})
	return streams
}

// hasMultiAppMigrationLayout reports whether any migration stream belongs to an additional app.
func (catalog Catalog) hasMultiAppMigrationLayout() bool {
	for _, stream := range catalog.knownMigrationStreams() {
		if stream.App != "app" {
			return true
		}
	}
	return false
}

// ForApp returns every registered connection stream for one app.
func (catalog Catalog) ForApp(app string) []Stream {
	app = normalizeAppName(app)
	var streams []Stream
	for _, stream := range catalog.knownMigrationStreams() {
		if stream.App == app {
			streams = append(streams, stream)
		}
	}
	return streams
}

// Plan chooses the streams a migrate command should run for the active invocation.
func (catalog Catalog) Plan(activeApp, connection string, unqualified bool) []Stream {
	activeApp = normalizeAppName(activeApp)
	connection = str.Of(connection).Trim().ToLower().String()
	if connection != "" {
		return []Stream{
			{
				App:                activeApp,
				Connection:         normalizeConnectionName(connection),
				DatabaseConnection: databaseConnectionName(activeApp, connection),
			},
		}
	}
	if catalog.hasMultiAppMigrationLayout() && activeApp == "app" && unqualified {
		return catalog.knownMigrationStreams()
	}
	if catalog.hasMultiAppMigrationLayout() {
		streams := catalog.ForApp(activeApp)
		if len(streams) > 0 {
			return streams
		}
		return nil
	}
	return []Stream{
		{
			App:                activeApp,
			Connection:         "default",
			DatabaseConnection: databaseConnectionName(activeApp, "default"),
		},
	}
}
