package atlas

import (
	"os"
	"path/filepath"
	"strings"

	atlasproject "github.com/goforj/goforj/internal/atlas/project"
	"github.com/goforj/goforj/project"
	"github.com/goforj/goforj/version"
	"gopkg.in/yaml.v3"
)

// Project discovers Atlas project metadata from the current GoForj project.
func Project(root string) atlasproject.Project {
	discovered, err := atlasproject.Discover(root)
	if err != nil {
		discovered = atlasproject.Project{Root: root, Name: "goforj-project"}
	}
	discovered.GoForjVersion = version.String()

	cfg, err := loadProjectConfig(root)
	if err != nil {
		return discovered.WithDiscoveredDefaults()
	}
	discovered.Name = firstNonEmpty(cfg.ProjectName, discovered.Name)
	discovered.GoForjVersion = firstNonEmpty(cfg.Render.GoForjVersion, discovered.GoForjVersion)
	discovered.Components = componentNames(project.ProjectComponents(cfg))
	discovered.FrontendKit = string(cfg.Render.StarterKit)
	discovered.DatabaseDriver = cfg.Render.Components.DatabaseDriver()
	if cfg.Render.Components.WithResolvedDependencies().Jobs {
		discovered.QueueDriver = loadAtlasEnv(root)["QUEUE_DRIVER"]
	} else {
		discovered.QueueDriver = ""
	}
	discovered.Apps = atlasAppsFromConfig(root, cfg, discovered.Apps)

	return discovered.WithDiscoveredDefaults()
}

// loadProjectConfig loads the requested Project without changing the process working directory.
func loadProjectConfig(root string) (*project.Config, error) {
	content, err := os.ReadFile(filepath.Join(root, ".goforj.yml"))
	if err != nil {
		return nil, err
	}
	var cfg project.Config
	if err := yaml.Unmarshal(content, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// componentNames converts enabled framework component keys to the labels used in agent guidance.
func componentNames(components project.Components) []string {
	names := []string{}
	for _, definition := range project.ComponentCatalog() {
		if components.Enabled(definition.Key) {
			names = append(names, strings.ReplaceAll(string(definition.Key), "_", "-"))
		}
	}
	return names
}

// firstNonEmpty selects the first nonblank value in precedence order.
func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
