package forj

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"goforj.dev/internal/envcontract"
	"goforj.dev/internal/envfile"
	"goforj.dev/project"
	"gopkg.in/yaml.v3"
)

// database keeps the App's migration and combined runtime on the same connection.
func (s *deploymentStack) database(name string, c project.Components, requirements []ProjectDescribeServiceRequirement) error {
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
		password := "${" + key + ":?missing " + key + "}"
		db, err := databaseService(driver, service, password)
		if err != nil {
			return err
		}
		s.Credentials = append(s.Credentials, key)
		s.Volumes[service] = struct{}{}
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
	if !c.DatabaseSQLite {
		return fmt.Errorf("no database service resolved for %s", name)
	}
	return nil
}

// externalDatabase selects an existing database only from the production file, never the developer's shell.
func (s *deploymentStack) externalDatabase(name string, requirement ProjectDescribeServiceRequirement) (bool, error) {
	data, err := os.ReadFile(filepath.Join(deploymentDir, ".env"))
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	lines := strings.Split(string(data), "\n")
	prefix := project.AppEnvironmentPrefix(name)
	if prefix != "" {
		prefix += "_"
	}
	host, configured := envfile.Lookup(lines, prefix+"DB_HOST")
	if !configured && requirement.Owner == "compose" {
		return false, nil
	}
	if strings.TrimSpace(host) == "" {
		return false, fmt.Errorf("set %sDB_HOST in %s/.env for the external %s database", prefix, deploymentDir, requirement.Driver)
	}
	env := s.Services[name]["environment"].(map[string]string)
	env["DB_DRIVER"] = requirement.Driver
	for _, key := range []string{"DB_HOST", "DB_PORT", "DB_DATABASE", "DB_USERNAME", "DB_PASSWORD"} {
		value, _ := envfile.Lookup(lines, prefix+key)
		if strings.TrimSpace(value) == "" {
			return false, fmt.Errorf("set %s%s in %s/.env for App %s", prefix, key, deploymentDir, name)
		}
		if prefix != "" {
			env[key] = "${" + prefix + key + ":?missing " + prefix + key + "}"
		}
		if key == "DB_PORT" {
			if port, err := strconv.ParseUint(value, 10, 16); err != nil || port == 0 {
				return false, fmt.Errorf("expected %sDB_PORT between 1 and 65535 in %s/.env", prefix, deploymentDir)
			}
		}
	}
	return true, nil
}

// databaseService reuses the catalog's image and health policy without its development port bindings.
func databaseService(driver, volume, password string) (map[string]any, error) {
	components := project.Components{DatabasePostgres: driver == "postgres", DatabaseMySQL: driver == "mysql"}
	var catalog struct{ Services map[string]map[string]any }
	if err := yaml.Unmarshal(generatedDevCompose(components), &catalog); err != nil {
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
		result["healthcheck"] = map[string]any{"test": []string{"CMD", "pg_isready", "-U", "app", "-d", "app"}, "interval": "3s", "retries": 20}
	} else {
		source, err := templatesFS.ReadFile("containers/mariadb/Dockerfile")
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

// ensureCredentials generates a database password only when a new service needs one.
func (s deploymentStack) ensureCredentials(dir string) error {
	if len(s.Credentials) == 0 {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(dir, ".env"))
	if err != nil {
		return err
	}
	lines := strings.Split(string(data), "\n")
	for _, key := range s.Credentials {
		if value, _ := envfile.Lookup(lines, key); value != "" {
			continue
		}
		value, err := generateRandomToken("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789", 40)
		if err != nil {
			return err
		}
		if err := envcontract.SetLocal(dir, key, value); err != nil {
			return err
		}
	}
	return nil
}
