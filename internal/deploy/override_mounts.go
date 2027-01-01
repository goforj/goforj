package deploy

import (
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// checkManagedMounts keeps runtime paths independent of the temporary client
// workspace. Check before activation, not when loading a saved release, so a
// project with a bad override can still export its settings and deploy a fix.
func checkManagedMounts(raw []byte) error {
	if len(raw) == 0 {
		return nil
	}
	type resource struct {
		File string `yaml:"file"`
	}
	var doc struct {
		Services map[string]struct {
			Volumes []any `yaml:"volumes"`
			Configs []any `yaml:"configs"`
			Secrets []any `yaml:"secrets"`
		} `yaml:"services"`
		Configs map[string]resource `yaml:"configs"`
		Secrets map[string]resource `yaml:"secrets"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return errors.New("check the service mounts in compose.override.yaml. Expected a valid Compose document")
	}
	for _, name := range slices.Sorted(maps.Keys(doc.Services)) {
		service := doc.Services[name]
		for _, mount := range service.Volumes {
			if !durableMount(mount) {
				return fmt.Errorf("services.%s.volumes in compose.override.yaml uses a client path. Use a named volume or an absolute path on the Docker host, such as /srv/shop/data:/data", name)
			}
		}
		// Build secrets are consumed by the builder. Only service-level
		// references need a mount that survives the deployment process.
		for _, group := range []struct {
			kind      string
			refs      []any
			resources map[string]resource
		}{{"configs", service.Configs, doc.Configs}, {"secrets", service.Secrets, doc.Secrets}} {
			for _, ref := range group.refs {
				source, _ := ref.(string)
				if fields, ok := ref.(map[string]any); ok {
					source, _ = fields["source"].(string)
				}
				if group.resources[source].File != "" || strings.Contains(source, "$") {
					return fmt.Errorf("services.%s.%s in compose.override.yaml requires a persistent file on the Docker host. Use a read-only bind mount with an absolute host path, or use env_file for environment variables", name, group.kind)
				}
			}
		}
	}
	return nil
}

// durableMount accepts named and anonymous volumes and daemon-owned Linux
// paths. A dynamic source can expand to a relative bind after validation.
func durableMount(mount any) bool {
	switch v := mount.(type) {
	case string:
		source, target, paired := strings.Cut(v, ":")
		if path.IsAbs(source) {
			return true
		}
		// Compose also recognizes drive-qualified client paths on Windows.
		if len(source) == 1 && (strings.HasPrefix(target, "\\") || strings.Contains(target, ":/")) {
			return false
		}
		return paired && source != "" && !strings.HasPrefix(source, ".") && !strings.ContainsAny(source, "$~/\\")
	case map[string]any:
		kind, _ := v["type"].(string)
		source, _ := v["source"].(string)
		if kind == "bind" {
			return path.IsAbs(source)
		}
		return !strings.Contains(kind, "$")
	default:
		return false
	}
}
