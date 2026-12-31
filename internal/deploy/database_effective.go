package deploy

import (
	"fmt"
	"maps"
	"net/url"
	"path"
	"slices"
	"strings"

	"goforj.dev/internal/compose"
	"goforj.dev/project"
	"goforj.dev/str/v3"
)

// deploymentDatabaseConnection records references rather than credentials so the
// effective migration connection can be saved safely in the release manifest.
type deploymentDatabaseConnection struct {
	name   string
	driver string
	keys   map[string]string
}

// key names the required production input when no nonempty fallback was selected.
func (connection deploymentDatabaseConnection) key(app, suffix string) string {
	if key := connection.keys[suffix]; key != "" {
		return key
	}
	root := "DB_"
	if connection.name != "default" {
		root += str.Of(connection.name).Snake().ToUpper().String() + "_"
	}
	return databaseKey(app, root+suffix)
}

// databaseFields follows the suffixes read by generated database connections.
var databaseFields = []string{"DRIVER", "DSN", "HOST", "PORT", "DATABASE", "SQLITE_DATABASE", "USERNAME", "PASSWORD"}

// namedDatabaseKey respects an explicitly empty App overlay. Runtime then
// falls back to that App's root, without inheriting a sibling's named value.
func namedDatabaseKey(app, name, suffix string, values map[string]string) string {
	key := "DB_" + strings.ToUpper(name) + "_" + suffix
	scoped := databaseKey(app, key)
	if _, ok := values[scoped]; ok {
		return scoped
	}
	return key
}

// resolveDatabaseConnection keeps each App's managed root isolated while applying
// runtime's named-connection, DSN and SQLite path precedence to explicit inputs.
func (s *deploymentStack) resolveDatabaseConnection(app string, c project.Components, values map[string]string) (deploymentDatabaseConnection, error) {
	name := strings.ToLower(strings.TrimSpace(values[databaseKey(app, "DB_DEFAULT")]))
	if name == "" {
		name = "default"
	}
	if name != "default" && str.Of(name).Snake().ToLower().String() != name {
		return deploymentDatabaseConnection{}, fmt.Errorf("set %s to a lowercase connection name using letters, digits and underscores", databaseKey(app, "DB_DEFAULT"))
	}
	connection := deploymentDatabaseConnection{name: name, keys: make(map[string]string)}
	for _, suffix := range databaseFields {
		key := databaseKey(app, "DB_"+suffix)
		if name != "default" {
			if named := namedDatabaseKey(app, name, suffix, values); values[named] != "" {
				key = named
			}
		}
		if values[key] == "" {
			continue
		}
		if strings.TrimSpace(values[key]) == "" && (suffix == "DSN" || suffix == "DRIVER" || suffix == "SQLITE_DATABASE") {
			return connection, fmt.Errorf("set %s to a non-whitespace value or leave it empty for App %s", key, app)
		}
		connection.keys[suffix] = key
	}
	if key := connection.keys["DRIVER"]; key != "" {
		var err error
		connection.driver, err = s.productionDatabaseDriver(app, key, values[key])
		if err != nil {
			return connection, err
		}
	} else {
		switch {
		case c.DatabaseMySQL:
			connection.driver = "mysql"
		case c.DatabasePostgres:
			connection.driver = "postgres"
		default:
			connection.driver = "sqlite"
		}
	}
	// An explicitly empty driver is an input error, whereas runtime permits empty
	// optional fields to fall through to the root connection.
	if value, ok := values[databaseKey(app, "DB_DRIVER")]; ok && strings.TrimSpace(value) == "" && connection.keys["DRIVER"] == "" {
		return connection, fmt.Errorf("set %s to sqlite, postgres or mysql in the production settings for App %s", databaseKey(app, "DB_DRIVER"), app)
	}
	if connection.keys["DSN"] != "" && connection.keys["HOST"] != "" {
		return connection, fmt.Errorf("conflicting %s and %s for App %s: supply either a DSN or host settings", connection.keys["DSN"], connection.keys["HOST"], app)
	}
	if connection.driver == "sqlite" {
		key := connection.keys["DSN"]
		if key == "" {
			key = connection.keys["SQLITE_DATABASE"]
		}
		if key != "" && !persistentSQLitePath(values[key]) {
			return connection, fmt.Errorf("set %s to a file-backed SQLite path under /data for App %s", key, app)
		}
	}
	return connection, nil
}

// persistentSQLitePath requires the same durable volume for migration and runtime,
// including explicit file URIs, and rejects memory databases and escaped paths.
func persistentSQLitePath(value string) bool {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, "file:") {
		parsed, err := url.Parse(value)
		if err != nil || parsed.Host != "" || parsed.Fragment != "" || parsed.Query().Get("mode") == "memory" {
			return false
		}
		value = parsed.Path
		if value == "" {
			value, err = url.PathUnescape(parsed.Opaque)
			if err != nil {
				return false
			}
		}
	} else {
		value, _, _ = strings.Cut(value, "?")
	}
	return strings.HasPrefix(path.Clean(value), "/data/")
}

// pin freezes the selected default and its fallbacks so env_file cannot redirect
// a managed connection through a higher-priority DSN or named App overlay.
func (connection deploymentDatabaseConnection) pin(app string, env map[string]string) {
	env["DB_DEFAULT"] = connection.name
	env["DB_DSN"] = ""
	env["DB_SQLITE_DATABASE"] = ""
	for _, suffix := range []string{"DSN", "SQLITE_DATABASE"} {
		if key := connection.keys[suffix]; key != "" {
			env["DB_"+suffix] = compose.FileValue(key)
		}
	}
	if app != project.DefaultAppName {
		env[databaseKey(app, "DB_DEFAULT")] = connection.name
	}
	for _, suffix := range databaseFields {
		key := "DB_" + suffix
		value := env[key]
		if app != project.DefaultAppName {
			env[databaseKey(app, key)] = value
		}
		if connection.name != "default" {
			named := "DB_" + strings.ToUpper(connection.name) + "_" + suffix
			env[named] = value
			env[databaseKey(app, named)] = value
		}
	}
}

// validateNamedDatabases checks production-only named drivers against generation's
// inventory without permitting settings to expand the compiled build contract.
func (s *deploymentStack) validateNamedDatabases(app string, values map[string]string) error {
	prefix := project.AppEnvironmentPrefix(app)
	names := map[string]bool{}
	for key := range values {
		if prefix != "" && strings.HasPrefix(key, prefix+"_") {
			key = strings.TrimPrefix(key, prefix+"_")
		}
		if !strings.HasPrefix(key, "DB_") {
			continue
		}
		child := strings.TrimPrefix(key, "DB_")
		separator := strings.LastIndexByte(child, '_')
		if separator < 1 {
			continue
		}
		switch child[separator+1:] {
		case "DRIVER", "DSN", "HOST":
			names[strings.ToLower(child[:separator])] = true
		}
	}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		dsnKey := namedDatabaseKey(app, name, "DSN", values)
		hostKey := namedDatabaseKey(app, name, "HOST", values)
		if strings.TrimSpace(values[dsnKey]) != "" && strings.TrimSpace(values[hostKey]) != "" {
			return fmt.Errorf("conflicting %s and %s for App %s: supply either a DSN or host settings", dsnKey, hostKey, app)
		}
		key := namedDatabaseKey(app, name, "DRIVER", values)
		if value := strings.TrimSpace(values[key]); value != "" {
			if _, err := s.productionDatabaseDriver(app, key, value); err != nil {
				return err
			}
		}
	}
	return nil
}
