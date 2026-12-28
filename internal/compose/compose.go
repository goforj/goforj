// Package compose shares Docker Compose conventions between deployment and App commands.
package compose

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"

	"goforj.dev/internal/envfile"
)

// Environment keeps development profiles and project names out of production commands.
// An explicit SSH destination also takes precedence over the caller's Docker context.
func Environment(remote bool) []string {
	env := os.Environ()
	result := env[:0]
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "COMPOSE_") || remote && (key == "DOCKER_HOST" || key == "DOCKER_CONTEXT") {
			continue
		}
		result = append(result, entry)
	}
	return result
}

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

// ManifestEnvironment applies identical database precedence to a file and a saved release on stdin.
func ManifestEnvironment(manifest []byte, envPath string, remote bool) ([]string, error) {
	env := Environment(remote)
	if !bytes.HasPrefix(manifest, []byte(GeneratedHeader)) {
		return env, nil
	}
	keys := make(map[string]bool)
	for _, reference := range strings.Split(string(manifest), "${")[1:] {
		key, suffix, found := strings.Cut(reference, ":?missing ")
		if found && envfile.IsValidKey(key) && strings.HasPrefix(suffix, key+"}") {
			keys[key] = true
		}
	}
	if len(keys) == 0 {
		return env, nil
	}
	content, err := os.ReadFile(envPath)
	if err != nil {
		return nil, err
	}
	env = slices.DeleteFunc(env, func(entry string) bool {
		key, _, _ := strings.Cut(entry, "=")
		return keys[key]
	})
	values := envfile.Values(strings.Split(string(content), "\n"))
	for key := range keys {
		// File-only expansion must match validation, including indirect references.
		if value, found := values[key]; found {
			env = append(env, key+"="+value)
		}
	}
	return env, nil
}

// dockerContextKey scopes the Docker CLI selection to one deployment or console.
type dockerContextKey struct{}

// WithDockerContext keeps a concurrent docker context use from redirecting later subprocesses.
func WithDockerContext(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, dockerContextKey{}, name)
}

// DockerContext returns the CLI context to pass to child controllers as DOCKER_CONTEXT.
func DockerContext(ctx context.Context) string {
	name, _ := ctx.Value(dockerContextKey{}).(string)
	return name
}

// Docker isolates every deployment subprocess from development Compose settings.
// A target contains only the explicit Docker connection flags, when present.
func Docker(ctx context.Context, target []string, args ...string) *exec.Cmd {
	if name := DockerContext(ctx); len(target) == 0 && name != "" {
		target = []string{"--context", name}
	}
	cmd := exec.CommandContext(ctx, "docker", slices.Concat(target, args)...)
	cmd.Env = Environment(len(target) > 0)
	return cmd
}

// Container selects only the fields needed for dispatch and published addresses.
type Container struct {
	ID, Project, Service, State, Health string
	Publishers                          []struct {
		URL, Protocol             string
		TargetPort, PublishedPort uint16
	}
}

// Containers reads both the JSON array and JSON stream formats of compose ps.
func Containers(output []byte) ([]Container, error) {
	var rows []Container
	if bytes.HasPrefix(bytes.TrimSpace(output), []byte("[")) {
		err := json.Unmarshal(output, &rows)
		return rows, err
	}
	decoder := json.NewDecoder(bytes.NewReader(output))
	for {
		var row Container
		if err := decoder.Decode(&row); err == io.EOF {
			return rows, nil
		} else if err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
}
