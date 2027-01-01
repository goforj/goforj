package deploy

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"goforj.dev/internal/envfile"
	"goforj.dev/project"
	"gopkg.in/yaml.v3"
)

// configureOrigin keeps the managed origin in the release, so a domain change
// cannot leave a generated default behind in the operator's private settings.
func (p *deploymentPlan) configureOrigin() error {
	if !p.defaultHTTP() {
		return nil
	}
	env := p.Services[project.DefaultAppName]["environment"].(map[string]string)
	delete(env, "APP_URL")
	if p.Domain == "" {
		return nil
	}
	path := p.environmentFile
	if path == "" {
		path = filepath.Join(p.work.directory(), ".env")
	}
	settings, err := optionalInput(path)
	if err != nil {
		return err
	}
	if hasAppURL(settings) {
		return nil
	}
	explicit, err := p.overrideOrigin()
	if err != nil || explicit {
		return err
	}
	env["APP_URL"] = "https://" + p.Domain
	return nil
}

// overrideOrigin preserves service env_file values, which Compose does not use
// as interpolation sources and would otherwise replace with our environment map.
func (p deploymentPlan) overrideOrigin() (bool, error) {
	if !p.override {
		return false, nil
	}
	dir := p.work.directory()
	raw, err := optionalInput(filepath.Join(dir, "compose.override.yaml"))
	if err != nil {
		return false, err
	}
	var doc struct {
		Services map[string]struct {
			EnvFile yaml.Node `yaml:"env_file"`
		}
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return false, fmt.Errorf("read App origin override: %w", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return false, err
	}
	defer root.Close()
	collector := overrideCollector{files: make(overrideFiles)}
	service := doc.Services[project.DefaultAppName]
	if err := collector.collectEnv(root, &service.EnvFile); err != nil {
		return false, fmt.Errorf("read App origin settings: %w", err)
	}
	for _, file := range collector.files {
		if hasAppURL(file.Data) {
			return true, nil
		}
	}
	return false, nil
}

// hasAppURL treats an empty or unset service variable as an explicit choice too.
func hasAppURL(data []byte) bool {
	if _, found := envfile.Values(strings.Split(string(data), "\n"))["APP_URL"]; found {
		return true
	}
	for line := range strings.Lines(string(data)) {
		if strings.TrimSpace(line) == "APP_URL" {
			return true
		}
	}
	return false
}
