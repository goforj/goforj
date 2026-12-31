package deploy

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"goforj.dev/internal/compose"
	"goforj.dev/internal/descriptor"
	"goforj.dev/internal/envcontract"
	"goforj.dev/internal/envfile"
	"goforj.dev/internal/generate"
	"goforj.dev/project"
	"goforj.dev/templates"
	"gopkg.in/yaml.v3"
)

// database keeps the App's migration and combined runtime on the same connection.
func (s *deploymentStack) database(name string, c project.Components, requirements []descriptor.ServiceRequirement, settings map[string]string) error {
	if !c.HasDatabase() {
		return nil
	}
	connection, err := s.resolveDatabaseConnection(name, c, settings)
	if err != nil {
		return err
	}
	if err := s.validateNamedDatabases(name, settings); err != nil {
		return err
	}
	env := s.Services[name]["environment"].(map[string]string)
	switch {
	case connection.driver == "sqlite":
		setSQLiteDatabase(env)
	case connection.keys["DSN"] != "":
		env["DB_DRIVER"] = connection.driver
	default:
		requirement := databaseRequirement(name, connection, requirements)
		if requirement.Driver == "" {
			return fmt.Errorf("no database service resolved for %s", name)
		}
		_, hostSet := settings[connection.key(name, "HOST")]
		if hostSet || requirement.Owner != "compose" {
			if err := connection.external(name, env, settings); err != nil {
				return err
			}
		} else if err := s.managedDatabase(name, requirement); err != nil {
			return err
		}
	}
	connection.pin(name, env)
	return nil
}

// managedDatabase binds both processes to the private database service and
// reuses the host's original credential for an existing volume.
func (s *deploymentStack) managedDatabase(name string, requirement descriptor.ServiceRequirement) error {
	driver := requirement.Driver
	service := "database_" + name
	key := managedPasswordKey(name)
	password := compose.FileValue(key)
	db, err := databaseService(driver, service, password)
	if err != nil {
		return err
	}
	s.passwordKeys[service] = key
	s.Volumes[service] = deploymentVolume{}
	s.Services[service] = db
	migration := s.Services["migrate_"+name]
	migration["depends_on"] = map[string]any{service: map[string]string{"condition": "service_healthy"}}
	env := migration["environment"].(map[string]string)
	env["DB_DRIVER"] = driver
	env["DB_HOST"] = service
	env["DB_PORT"] = fmt.Sprint(requirement.Endpoints[0].NativePort)
	env["DB_DATABASE"] = "app"
	env["DB_USERNAME"] = "app"
	env["DB_PASSWORD"] = password
	return nil
}

// managedPasswordKey ties a managed volume to the same private setting across deployments.
func managedPasswordKey(app string) string {
	return "FORJ_" + project.AppEnvironmentPrefix("app-"+app) + "_DB_PASSWORD"
}

// retryDatabaseSettings recovers credentials for volumes initialized before a
// failed migration. Only newly introduced managed passwords can cross over.
// The failed release's other settings must never replace the active ones.
func (s hostRecord) retryDatabaseSettings(env []byte) []byte {
	p := s.Pending
	if p == nil || p.Rollback || !p.Release.Migrates {
		return env
	}
	lines := strings.Split(string(env), "\n")
	current := envfile.Values(lines)
	active := envfile.Values(strings.Split(string(s.Environment), "\n"))
	staged := envfile.Values(strings.Split(string(p.Environment), "\n"))
	for _, app := range p.Release.Apps {
		key := managedPasswordKey(app)
		if current[key] != "" || active[key] != "" || staged[key] == "" || !strings.Contains(p.Release.Manifest, compose.FileValue(key)) {
			continue
		}
		lines = envfile.SetFinal(lines, key, envfile.EncodeValue(staged[key]))
	}
	return []byte(strings.Join(lines, "\n"))
}

// setSQLiteDatabase keeps the App and its migration on the same persistent volume.
func setSQLiteDatabase(env map[string]string) {
	env["DB_DRIVER"] = "sqlite"
	env["DB_DATABASE"] = "/data/_data/sqlite/app.db"
}

// databaseRequirement preserves ownership for a matching service. A production-only
// network driver gets a managed database unless production settings supply a host.
func databaseRequirement(name string, connection deploymentDatabaseConnection, requirements []descriptor.ServiceRequirement) descriptor.ServiceRequirement {
	driver := connection.driver
	for _, requirement := range requirements {
		if requirement.Kind == "database" && slices.Contains(requirement.Consumers, name) && requirement.Driver == driver {
			return requirement
		}
	}
	if connection.keys["DRIVER"] == "" {
		return descriptor.ServiceRequirement{}
	}
	port := 5432
	if driver == "mysql" {
		port = 3306
	}
	return descriptor.ServiceRequirement{
		Kind: "database", Owner: "compose", Driver: driver, Consumers: []string{name},
		Endpoints: []descriptor.ServiceEndpoint{{NativePort: port}},
	}
}

// databaseKey keeps a named App's migrations from inheriting the default App's production connection.
func databaseKey(name, key string) string {
	if prefix := project.AppEnvironmentPrefix(name); prefix != "" {
		return prefix + "_" + key
	}
	return key
}

// productionDatabaseDriver checks explicit overrides against the same Project
// inputs used by code generation. Read that inventory at most once per stack.
func (s *deploymentStack) productionDatabaseDriver(name, key, value string) (string, error) {
	driver := project.CanonicalResourceDriver(project.ResourceDatabase, value)
	if driver != "sqlite" && driver != "postgres" && driver != "mysql" {
		return "", fmt.Errorf("set %s to sqlite, postgres or mysql in the production settings for App %s", key, name)
	}
	if s.dbDrivers == nil {
		drivers, err := generate.ProjectDatabaseDrivers(s.source)
		if err != nil {
			return "", fmt.Errorf("resolve compiled database drivers: %w", err)
		}
		s.dbDrivers = drivers
	}
	if !slices.Contains(s.dbDrivers, driver) {
		return "", fmt.Errorf("production database driver %s selected by %s for App %s is not compiled. Add it to DB_SUPPORTED_DRIVERS in the Project and run forj generate --db", driver, key, name)
	}
	return driver, nil
}

// external reads every required field from the production file. The caller
// can correct a missing field without seeing its value in command output.
func (connection deploymentDatabaseConnection) external(name string, env, values map[string]string) error {
	env["DB_DRIVER"] = connection.driver
	for _, key := range []string{"DB_HOST", "DB_PORT", "DB_DATABASE", "DB_USERNAME", "DB_PASSWORD"} {
		source := connection.key(name, strings.TrimPrefix(key, "DB_"))
		value := values[source]
		if strings.TrimSpace(value) == "" {
			return fmt.Errorf("set %s in the production settings for App %s. %s", source, name, externalDatabaseSettingsGuidance(name))
		}
		env[key] = compose.FileValue(source)
		if key == "DB_PORT" {
			if port, err := strconv.ParseUint(value, 10, 16); err != nil || port == 0 {
				return fmt.Errorf("expected %s between 1 and 65535 in the production settings. %s", source, externalDatabaseSettingsGuidance(name))
			}
		}
	}
	return nil
}

// externalDatabaseSettingsGuidance makes initial connection inputs discoverable without replacing live settings with a partial file.
func externalDatabaseSettingsGuidance(name string) string {
	keys := []string{"DB_HOST", "DB_PORT", "DB_DATABASE", "DB_USERNAME", "DB_PASSWORD"}
	for i, key := range keys {
		keys[i] = databaseKey(name, key)
	}
	return fmt.Sprintf("Include %s and the App secrets in one private file outside Git.\nFirst deploy    forj deploy --env-file PATH\nExisting host   Export with forj deploy:settings --out DIR, edit DIR/.env and redeploy with --env-file DIR/.env. Use the same --target", strings.Join(keys, ", "))
}

// databaseService reuses the catalog's image and health policy without its development port bindings.
func databaseService(driver, volume, password string) (map[string]any, error) {
	components := project.Components{DatabasePostgres: driver == "postgres", DatabaseMySQL: driver == "mysql"}
	var catalog struct{ Services map[string]map[string]any }
	generated, err := compose.RenderDevelopment(components)
	if err != nil {
		return nil, err
	}
	if err := yaml.Unmarshal(generated, &catalog); err != nil {
		return nil, err
	}
	base := catalog.Services[driver]
	if base == nil {
		return nil, fmt.Errorf("unsupported deployment database %q", driver)
	}
	result := map[string]any{"restart": base["restart"]}
	if driver == "postgres" {
		result["image"] = base["image"]
		result["environment"] = map[string]string{"POSTGRES_DB": "app", "POSTGRES_USER": "app", "POSTGRES_PASSWORD": password}
		result["volumes"] = []string{volume + ":/var/lib/postgresql/data"}
		// PostgreSQL's temporary initialization server accepts socket connections before migrations can use TCP.
		result["healthcheck"] = map[string]any{"test": []string{"CMD", "pg_isready", "-h", "127.0.0.1", "-U", "app", "-d", "app"}, "interval": "3s", "retries": 20}
	} else {
		source, err := templates.FS.ReadFile("containers/mariadb/Dockerfile")
		if err != nil {
			return nil, err
		}
		first, _, _ := strings.Cut(string(source), "\n")
		result["image"] = strings.TrimPrefix(first, "FROM ")
		result["environment"] = map[string]string{"MARIADB_DATABASE": "app", "MARIADB_USER": "app", "MARIADB_PASSWORD": password, "MARIADB_RANDOM_ROOT_PASSWORD": "1"}
		result["volumes"] = []string{volume + ":/var/lib/mysql"}
		result["healthcheck"] = base["healthcheck"]
	}
	return result, nil
}

// missingDatabasePasswords indexes absent keys by their Compose volume so adding
// a new App never requires rotating a password for a database that already has data.
func (s deploymentStack) missingDatabasePasswords(dir string) (map[string]string, error) {
	if len(s.passwordKeys) == 0 {
		return nil, nil
	}
	data, err := os.ReadFile(filepath.Join(dir, ".env"))
	if err != nil {
		return nil, err
	}
	values := envfile.Values(strings.Split(string(data), "\n"))
	missing := make(map[string]string)
	for volume, key := range s.passwordKeys {
		if values[key] == "" {
			missing[volume] = key
		}
	}
	return missing, nil
}

// checkDatabasePasswords only generates passwords for databases absent from the saved manifest.
func (p *deploymentPlan) checkDatabasePasswords(manifest string) error {
	if p.createEnv {
		return nil
	}
	missing, err := p.missingDatabasePasswords(p.work.directory())
	if err != nil || len(missing) == 0 {
		return err
	}
	for _, key := range slices.Sorted(maps.Values(missing)) {
		ref := compose.FileValue(key)
		if strings.Contains(manifest, ref) {
			return restoreDatabasePassword(key)
		}
	}
	p.newPasswordKeys = missing
	return nil
}

// restoreDatabasePassword names the missing input without disclosing its value.
func restoreDatabasePassword(key string) error {
	return fmt.Errorf("an existing database requires its original password. Restore %s from backup in the production settings and supply the complete file with --env-file", key)
}

// ensureCredentials generates a database password only when a new service needs one.
func (s deploymentStack) ensureCredentials(dir string) error {
	missing, err := s.missingDatabasePasswords(dir)
	if err != nil {
		return err
	}
	for _, key := range slices.Sorted(maps.Values(missing)) {
		value, err := envcontract.AlphanumericToken(40)
		if err != nil {
			return err
		}
		if err := envcontract.SetLocal(dir, key, value); err != nil {
			return err
		}
	}
	return nil
}
