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
)

// AlpineImage pins the multi-platform index for the deployment helper and generated App images.
// Updating this digest changes the recipe saved with new releases, leaving older releases reproducible.
const AlpineImage = "alpine@sha256:469c9ea410b9215eaee7976ba6c0639039b444be8e5d638f7abbada189971eb2"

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

// ReleaseEnvironment keeps the Docker and SSH client usable without letting a
// saved Compose override interpolate a teammate's development or CI secrets.
func ReleaseEnvironment(env []string) []string {
	filtered := make([]string, 0, 16)
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if transportVariable(key) {
			filtered = append(filtered, entry)
		}
	}
	return filtered
}

// transportVariable limits inheritance to client discovery, authentication and TLS.
func transportVariable(key string) bool {
	switch strings.ToUpper(key) {
	case "PATH", "HOME", "USER", "LOGNAME", "USERPROFILE", "SYSTEMROOT", "WINDIR", "PATHEXT",
		"TEMP", "TMP", "TMPDIR", "APPDATA", "LOCALAPPDATA", "XDG_RUNTIME_DIR", "XDG_CONFIG_HOME",
		"DOCKER_CONFIG", "DOCKER_HOST", "DOCKER_CONTEXT", "DOCKER_CERT_PATH", "DOCKER_TLS",
		"DOCKER_TLS_VERIFY", "DOCKER_API_VERSION", "SSH_AUTH_SOCK", "SSH_AGENT_PID",
		"SSH_ASKPASS", "SSH_ASKPASS_REQUIRE", "DISPLAY", "SSL_CERT_FILE", "SSL_CERT_DIR":
		return true
	}
	return false
}

// dockerContextKey scopes the Docker CLI selection to one deployment.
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
