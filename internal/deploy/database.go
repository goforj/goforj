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
	"goforj.dev/project"
	"goforj.dev/templates"
	"gopkg.in/yaml.v3"
)

// database keeps the App's migration and combined runtime on the same connection.
func (s *deploymentStack) database(name string, c project.Components, requirements []descriptor.ServiceRequirement) error {
	if !c.HasDatabase() {
		return nil
	}
	for _, requirement := range requirements {
		if requirement.Kind != "database" || !slices.Contains(requirement.Consumers, name) {
			continue
		}
		external, err := s.externalDatabase(name, requirement)
		if err != nil || external {
			return err
		}
		driver := requirement.Driver
		service := "database_" + name
		key := "FORJ_" + project.AppEnvironmentPrefix("app-"+name) + "_DB_PASSWORD"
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
		pinAppDatabase(name, env)
		return nil
	}
	if !c.DatabaseSQLite {
		return fmt.Errorf("no database service resolved for %s", name)
	}
	return nil
}

// pinAppDatabase keeps the runtime's App overlay from promoting a second,
// shell-interpolated copy of a database setting inherited through env_file.
func pinAppDatabase(name string, env map[string]string) {
	if prefix := project.AppEnvironmentPrefix(name); prefix != "" {
		for _, key := range []string{"DB_DRIVER", "DB_HOST", "DB_PORT", "DB_DATABASE", "DB_USERNAME", "DB_PASSWORD"} {
			env[prefix+"_"+key] = env[key]
		}
	}
}

// externalDatabase selects an existing database only from the production file, never the developer's shell.
func (s *deploymentStack) externalDatabase(name string, requirement descriptor.ServiceRequirement) (bool, error) {
	data, err := os.ReadFile(filepath.Join(deploymentDir, ".env"))
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	values := envfile.Values(strings.Split(string(data), "\n"))
	prefix := project.AppEnvironmentPrefix(name)
	if prefix != "" {
		prefix += "_"
	}
	host, configured := values[prefix+"DB_HOST"]
	if !configured && requirement.Owner == "compose" {
		return false, nil
	}
	if strings.TrimSpace(host) == "" {
		return false, fmt.Errorf("set %sDB_HOST in %s/.env for the external %s database", prefix, deploymentDir, requirement.Driver)
	}
	env := s.Services[name]["environment"].(map[string]string)
	env["DB_DRIVER"] = requirement.Driver
	for _, key := range []string{"DB_HOST", "DB_PORT", "DB_DATABASE", "DB_USERNAME", "DB_PASSWORD"} {
		value := values[prefix+key]
		if strings.TrimSpace(value) == "" {
			return false, fmt.Errorf("set %s%s in %s/.env for App %s", prefix, key, deploymentDir, name)
		}
		env[key] = compose.FileValue(prefix + key)
		if key == "DB_PORT" {
			if port, err := strconv.ParseUint(value, 10, 16); err != nil || port == 0 {
				return false, fmt.Errorf("expected %sDB_PORT between 1 and 65535 in %s/.env", prefix, deploymentDir)
			}
		}
	}
	pinAppDatabase(name, env)
	return true, nil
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

// checkDatabasePasswords checks both the portable bundle and the active release.
// A render for another host can replace the bundle without changing the running App.
func (p *deploymentPlan) checkDatabasePasswords(manifest string) error {
	if p.createEnv {
		return nil
	}
	missing, err := p.missingDatabasePasswords(deploymentDir)
	if err != nil || len(missing) == 0 {
		return err
	}
	if err := checkEphemeralDatabasePasswords(missing); err != nil {
		return err
	}
	history, err := readDeploymentHistory()
	if err != nil {
		return err
	}
	for _, key := range slices.Sorted(maps.Values(missing)) {
		ref := compose.FileValue(key)
		if strings.Contains(manifest, ref) || history.Active.Project == p.Name && strings.Contains(history.Active.Manifest, ref) {
			return restoreDatabasePassword(key)
		}
	}
	p.newPasswordKeys = missing
	return nil
}

// restoreDatabasePassword names the missing input without disclosing its value.
func restoreDatabasePassword(key string) error {
	return fmt.Errorf("an existing database requires its original password. Restore %s in %s/.env from backup before retrying", key, deploymentDir)
}

// checkEphemeralDatabasePasswords keeps runner cleanup from discarding newly generated credentials.
func checkEphemeralDatabasePasswords(missing map[string]string) error {
	if len(missing) == 0 || os.Getenv(ephemeralDeploymentEnvironment) != "1" {
		return nil
	}
	keys := strings.Join(slices.Sorted(maps.Values(missing)), ", ")
	return fmt.Errorf("set %s in the FORJ_PRODUCTION_ENV secret before deploying. Restore the original passwords for existing databases. The runner cannot retain generated passwords", keys)
}

// ensureCredentials generates a database password only when a new service needs one.
func (s deploymentStack) ensureCredentials(dir string) error {
	missing, err := s.missingDatabasePasswords(dir)
	if err != nil {
		return err
	}
	if err := checkEphemeralDatabasePasswords(missing); err != nil {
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
