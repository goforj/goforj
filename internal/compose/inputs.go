package compose

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"goforj.dev/internal/envfile"
	"goforj.dev/project"
	"gopkg.in/yaml.v3"
)

// FileValue marks an input that the generated Compose file requires from its production .env.
func FileValue(key string) string {
	return "${" + key + ":?missing " + key + "}"
}

// FileEnvironment pins generated database settings to their validated production file values.
// Overrides remain free to use other shell variables, even when they have similar names.
func FileEnvironment(path, envPath string, remote bool) ([]string, error) {
	manifest, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ManifestEnvironment(manifest, envPath, remote)
}

// ManifestEnvironment returns just the process environment for commands such as compose ps.
func ManifestEnvironment(manifest []byte, envPath string, remote bool) ([]string, error) {
	inputs, err := ResolveInputs(manifest, envPath, remote)
	return inputs.Env, err
}

// Inputs keeps the Docker environment and optional Compose overrides on one production file snapshot.
// Manifest replaces the base file on stdin. Overrides contains the same changes for a handoff overlay.
type Inputs struct {
	Env       []string
	Manifest  string
	Overrides map[string]map[string]any
	path      string
	digest    [sha256.Size]byte
}

// CheckEnvironment stops a multi-step deployment if a later Compose invocation
// would read different connection settings through env_file.
func (inputs Inputs) CheckEnvironment() error {
	if inputs.path == "" {
		return nil
	}
	current, err := os.ReadFile(inputs.path)
	if err != nil {
		return fmt.Errorf("recheck production settings: %w", err)
	}
	if sha256.Sum256(current) != inputs.digest {
		return fmt.Errorf("%s changed during deployment. Review the production settings and rerun forj deploy", inputs.path)
	}
	return nil
}

// ResolveInputs protects generated database settings, including optional connections added after rendering.
func ResolveInputs(manifest []byte, envPath string, remote bool) (Inputs, error) {
	return resolveInputs(manifest, envPath, remote, false)
}

// ReleaseInputs resolves host-backed settings independently of the operator's shell.
func ReleaseInputs(manifest []byte, envPath string, remote bool) (Inputs, error) {
	return resolveInputs(manifest, envPath, remote, true)
}

// resolveInputs keeps generated values pinned across startup, handoff and recovery.
func resolveInputs(manifest []byte, envPath string, remote, release bool) (Inputs, error) {
	inputs := Inputs{Env: Environment(remote)}
	if release {
		inputs.Env = ReleaseEnvironment(inputs.Env)
	}
	if !bytes.HasPrefix(manifest, []byte(GeneratedHeader)) {
		return inputs, nil
	}
	database := bytes.Contains(manifest, []byte("DB_DRIVER"))
	if !database && !bytes.Contains(manifest, []byte(":?missing ")) {
		return inputs, nil
	}
	content, err := os.ReadFile(envPath)
	if err != nil {
		return Inputs{}, err
	}
	values := envfile.Values(strings.Split(string(content), "\n"))
	if database {
		inputs.path = envPath
		inputs.digest = sha256.Sum256(content)
		if err := inputs.pinConnections(manifest, values); err != nil {
			return Inputs{}, err
		}
		if inputs.Manifest != "" {
			manifest = []byte(inputs.Manifest)
		}
	}
	keys := make(map[string]bool)
	for _, reference := range strings.Split(string(manifest), "${")[1:] {
		key, suffix, found := strings.Cut(reference, ":?missing ")
		if found && envfile.IsValidKey(key) && strings.HasPrefix(suffix, key+"}") {
			if release && !strings.Contains("_"+key, "_DB_") {
				return Inputs{}, fmt.Errorf("unexpected release setting %s outside the generated database configuration", key)
			}
			keys[key] = true
		}
	}
	inputs.Env = slices.DeleteFunc(inputs.Env, func(entry string) bool {
		key, _, _ := strings.Cut(entry, "=")
		return keys[key]
	})
	for key := range keys {
		// File-only expansion must match validation, including indirect references.
		if value, found := values[key]; found {
			inputs.Env = append(inputs.Env, key+"="+value)
		}
	}
	return inputs, nil
}

// pinConnections keeps file references identical for the full bundle and the temporary HTTPS App.
func (inputs *Inputs) pinConnections(manifest []byte, settings map[string]string) error {
	var doc struct {
		Services map[string]struct {
			Environment map[string]string `yaml:"environment,omitempty"`
			Fields      map[string]any    `yaml:",inline"`
		}
		Fields map[string]any `yaml:",inline"`
	}
	if err := yaml.Unmarshal(manifest, &doc); err != nil {
		return fmt.Errorf("read generated database services: %w", err)
	}
	overrides := make(map[string]map[string]any)
	for service, spec := range doc.Services {
		env := spec.Environment
		if env["FORJ_APP"] == "" || env["DB_DRIVER"] == "" {
			continue
		}
		if extra := connectionReferences(env, settings); len(extra) > 0 {
			maps.Copy(env, extra)
			overrides[service] = map[string]any{"environment": extra}
		}
	}
	if len(overrides) == 0 {
		return nil
	}
	body, err := yaml.Marshal(doc)
	if err != nil {
		return err
	}
	inputs.Manifest = GeneratedHeader + string(body)
	inputs.Overrides = overrides
	return nil
}

// connectionReferences pins optional settings without writing credentials into Compose or release history.
func connectionReferences(env, settings map[string]string) map[string]string {
	prefix := project.AppEnvironmentPrefix(env["FORJ_APP"])
	extra := make(map[string]string)
	for key, value := range settings {
		if !(strings.HasPrefix(key, "DB_") || prefix != "" && strings.HasPrefix(key, prefix+"_DB_")) || !envfile.IsValidKey(key) {
			continue
		}
		if _, managed := env[key]; managed {
			continue
		}
		switch key[strings.LastIndexByte(key, '_')+1:] {
		case "DEFAULT", "DSN", "DRIVER", "HOST", "PORT", "DATABASE", "USERNAME", "PASSWORD":
			if value == "" {
				extra[key] = ""
			} else {
				extra[key] = FileValue(key)
			}
		}
	}
	return extra
}
