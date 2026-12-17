package agents

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
)

// MCPServerConfig describes the project-level Atlas MCP server for an agent.
type MCPServerConfig struct {
	Name           string `json:"name"`
	Command        string `json:"command"`
	CWD            string `json:"cwd"`
	LocalToolchain bool   `json:"-"` // Pin the trusted executable in disposable Codex evaluation Projects.
	Required       bool   `json:"-"` // Evaluation treatments require a live server at startup.
}

// Args returns the stable command arguments for running Atlas through GoForj.
func (c MCPServerConfig) Args() []string {
	if c.Name == routerName {
		return []string{"atlas:mcp", "--router"}
	}
	return []string{"atlas:mcp"}
}

// DefaultMCPServerConfig returns the conventional GoForj Atlas MCP server config.
func DefaultMCPServerConfig() MCPServerConfig {
	return MCPServerConfig{
		Name:    "goforj-atlas",
		Command: "forj",
		CWD:     ".",
	}
}

// launcher describes the Project command that doctor can verify with a local stdio handshake.
type launcher struct {
	Args    []string `json:"args" toml:"args"`
	Command string   `json:"command" toml:"command"`
	CWD     string   `json:"cwd" toml:"cwd"`
	Enabled *bool    `json:"enabled,omitempty" toml:"enabled"`
}

// openCodeLauncher models OpenCode's local process as a single argument vector.
type openCodeLauncher struct {
	Type    string   `json:"type"`
	Command []string `json:"command"`
	Enabled *bool    `json:"enabled,omitempty"`
}

// ProjectMCPConfigured reports whether the agent registers the same Atlas command that doctor probes.
func ProjectMCPConfigured(agent Agent, root string) (bool, error) {
	path := agent.MCPConfigPath(root)
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	cfg := DefaultMCPServerConfig()
	var entry launcher
	if agent == Codex {
		var native struct {
			Servers map[string]launcher `toml:"mcp_servers"`
		}
		if err := toml.Unmarshal(content, &native); err != nil {
			return false, err
		}
		entry = native.Servers[cfg.Name]
	} else {
		_, servers, err := jsonServers(content, serverMapKey(agent))
		if err != nil {
			return false, err
		}
		raw, ok := servers[cfg.Name]
		if !ok {
			return false, nil
		}
		if agent == OpenCode {
			var local openCodeLauncher
			if err := json.Unmarshal(raw, &local); err != nil {
				return false, err
			}
			return local.Type == "local" && (local.Enabled == nil || *local.Enabled) && slices.Equal(local.Command, append([]string{cfg.Command}, cfg.Args()...)), nil
		}
		if err := json.Unmarshal(raw, &entry); err != nil {
			return false, err
		}
	}
	return (entry.Enabled == nil || *entry.Enabled) && entry.Command == cfg.Command && slices.Equal(entry.Args, cfg.Args()) && (entry.CWD == "." || entry.CWD == ""), nil
}

// jsonServers retains unrelated JSON values verbatim, including integers larger than a float64 can represent.
func jsonServers(content []byte, key string) (map[string]json.RawMessage, map[string]json.RawMessage, error) {
	settings := map[string]json.RawMessage{}
	servers := map[string]json.RawMessage{}
	if len(bytes.TrimSpace(content)) > 0 {
		if err := json.Unmarshal(content, &settings); err != nil {
			return nil, nil, err
		}
		if settings == nil {
			return nil, nil, errors.New("agent configuration must be a JSON object")
		}
	}
	if raw, exists := settings[key]; exists {
		if err := json.Unmarshal(raw, &servers); err != nil {
			return nil, nil, fmt.Errorf("read %s: %w", key, err)
		}
		if servers == nil {
			return nil, nil, fmt.Errorf("%s must be a JSON object", key)
		}
	}
	return settings, servers, nil
}

// MCPConfigEdit holds a validated change to an agent's native launcher configuration.
type MCPConfigEdit struct {
	Path    string
	content []byte
	Changed bool
}

// PlanMCPConfig validates an installation or removal without touching the Project.
func PlanMCPConfig(agent Agent, root string, server MCPServerConfig, install bool) (MCPConfigEdit, error) {
	path := agent.MCPConfigPath(root)
	before, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return MCPConfigEdit{}, err
	}
	var after []byte
	if agent == Codex {
		updated, updateErr := updateTOMLServer(string(before), server, install)
		err = updateErr

		after = []byte(updated)
	} else {
		after, err = updateJSONServer(before, serverMapKey(agent), server, install)
	}
	if err != nil {
		return MCPConfigEdit{}, fmt.Errorf("configure %s: %w", path, err)
	}
	return MCPConfigEdit{Path: path, content: after, Changed: !bytes.Equal(before, after)}, nil
}

// Apply publishes a planned launcher update, preserving native files that have no Atlas entry.
func (edit MCPConfigEdit) Apply() error {
	if !edit.Changed {
		return nil
	}
	if len(edit.content) == 0 {
		return os.Remove(edit.Path)
	}
	return WriteNativeFile(edit.Path, edit.content)
}

// serverMapKey follows the native JSON schema for each client.
func serverMapKey(agent Agent) string {
	if agent == OpenCode {
		return "mcp"
	}
	if agent == Copilot {
		return "servers"
	}
	return "mcpServers"
}

// updateJSONServer edits the Atlas entry while preserving all unrelated settings.
func updateJSONServer(content []byte, key string, server MCPServerConfig, install bool) ([]byte, error) {
	settings, servers, err := jsonServers(content, key)
	if err != nil {
		return nil, err
	}
	if install {
		var entry any = launcher{Command: server.Command, Args: server.Args(), CWD: server.CWD}
		if key == "mcp" {
			entry = openCodeLauncher{Type: "local", Command: append([]string{server.Command}, server.Args()...)}
		}
		servers[server.Name], err = json.Marshal(entry)
		if err != nil {
			return nil, err
		}
	} else {
		if _, ok := servers[server.Name]; !ok {
			return content, nil
		}
		delete(servers, server.Name)
	}
	if len(servers) == 0 {
		delete(settings, key)
	} else {
		raw, err := json.Marshal(servers)
		if err != nil {
			return nil, err
		}
		settings[key] = raw
	}
	if len(settings) == 0 {
		return nil, nil
	}
	output, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(output, '\n'), nil
}

// updateTOMLServer edits the Atlas table using parser offsets so comments, quoting, and multiline strings in other tables survive.
func updateTOMLServer(existing string, server MCPServerConfig, install bool) (string, error) {
	var config struct {
		Servers map[string]any `toml:"mcp_servers"`
	}
	if err := toml.Unmarshal([]byte(existing), &config); err != nil {
		return "", err
	}
	if _, exists := config.Servers[server.Name]; !install && !exists {
		return existing, nil
	}
	var p unstable.Parser
	p.Reset([]byte(existing))
	var kept strings.Builder
	var table []string
	cursor := 0
	for p.NextExpression() {
		expr := p.Expression()
		keys := expr.Key()
		var parts []string
		for keys.Next() {
			parts = append(parts, string(keys.Node().Data))
		}
		from, to := 0, 0
		if expr.Kind == unstable.KeyValue {
			parts = append(slices.Clone(table), parts...)
			from = int(expr.Raw.Offset)
			to = from + int(expr.Raw.Length)
		} else {
			table = parts
			from = int(expr.Child().Raw.Offset)
			to = from
		}
		if expr.Kind == unstable.KeyValue && slices.Equal(parts, []string{"mcp_servers"}) {
			if expr.Value().Kind != unstable.InlineTable {
				return "", errors.New("mcp_servers must be a TOML table")
			}
			// A closed inline table must be edited in place. Keep other settings and the trailing comment at their original positions.
			if install {
				entry := map[string]any{"command": server.Command, "args": server.Args()}
				if server.CWD != "" {
					entry["cwd"] = server.CWD
				}
				if server.LocalToolchain {
					entry["env"] = map[string]string{"GOFORJ_TOOLCHAIN": "local"}
				}
				if server.Required {
					entry["required"] = true
				}
				config.Servers[server.Name] = entry
			} else {
				delete(config.Servers, server.Name)
			}
			var inline bytes.Buffer
			if err := toml.NewEncoder(&inline).SetTablesInline(true).Encode(map[string]any{"mcp_servers": config.Servers}); err != nil {
				return "", err
			}
			return existing[:from] + strings.TrimSuffix(inline.String(), "\n") + existing[to:], nil
		}
		if len(parts) < 2 || parts[0] != "mcp_servers" || parts[1] != server.Name {
			continue
		}
		start := strings.LastIndexByte(existing[:from], '\n') + 1
		end := len(existing)
		if newline := strings.IndexByte(existing[to:], '\n'); newline >= 0 {
			end = to + newline + 1
		}
		kept.WriteString(existing[cursor:start])
		cursor = end
	}
	if err := p.Error(); err != nil {
		return "", err
	}
	kept.WriteString(existing[cursor:])
	base := kept.String()
	if !install {
		if strings.TrimSpace(base) == "" {
			return "", nil
		}
		return base, nil
	}
	args, _ := json.Marshal(server.Args())
	block := "[mcp_servers." + server.Name + "]\ncommand = " + quoteTOML(server.Command) + "\nargs = " + string(args) + "\n"
	if server.CWD != "" {
		block += "cwd = " + quoteTOML(server.CWD) + "\n"
	}
	if server.LocalToolchain {
		block += "env = { GOFORJ_TOOLCHAIN = \"local\" }\n"
	}
	if server.Required {
		block += "required = true\n"
	}
	base = strings.TrimRight(base, "\n")
	if base == "" {
		return block, nil
	}
	return base + "\n\n" + block, nil
}

// quoteTOML quotes the small string surface used by Atlas MCP configuration.
func quoteTOML(value string) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}
