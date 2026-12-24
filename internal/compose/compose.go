// Package compose shares Docker Compose conventions between deployment and App commands.
package compose

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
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
