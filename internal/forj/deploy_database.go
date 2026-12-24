package forj

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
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
		if requirement.Owner != "compose" {
			return fmt.Errorf("App %s uses an external %s database, supply production settings before deployment", name, requirement.Driver)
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
