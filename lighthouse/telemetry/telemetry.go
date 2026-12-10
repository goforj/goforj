// Package telemetry defines the data exchanged between an App and its Lighthouse agents.
package telemetry

import "time"

// AgentInfo represents a connected agent.
type AgentInfo struct {
	ID           string    `json:"id"`
	Key          string    `json:"key"`
	GroupKey     string    `json:"group_key"`
	InstanceKey  string    `json:"instance_key"`
	Source       string    `json:"source"`
	Project      string    `json:"project,omitempty"`
	App          string    `json:"app"`
	Version      string    `json:"version"`
	Env          string    `json:"env"`
	Capabilities []string  `json:"capabilities"`
	InstanceID   string    `json:"instance_id"`
	InstanceKind string    `json:"instance_kind"`
	Host         string    `json:"host"`
	StartedAt    time.Time `json:"started_at"`
	ConnectedAt  time.Time `json:"connected_at"`
	LastSeen     time.Time `json:"last_seen"`
}

// LogEntry represents a streamed log entry from an agent.
type LogEntry struct {
	Level   string         `json:"level"`
	Message string         `json:"message"`
	Source  string         `json:"source"`
	App     string         `json:"app,omitempty"`
	Time    string         `json:"time"`
	Fields  map[string]any `json:"fields,omitempty"`
}

// InspectSink routes records and reports when a source should capture.
type InspectSink[R any] interface {
	// Active checks the publisher responsible for this capture source.
	Active(source string) bool
	// Publish queues a finished record on its owning agent.
	Publish(R)
}
