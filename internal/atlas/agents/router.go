package agents

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"
)

const routerName = "goforj-router"

// RouterPath uses the same native profile as the discovery instructions.
func (a Agent) RouterPath() (string, error) {
	path, err := a.DiscoveryPath()
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(path)
	switch a {
	case Codex:
		return filepath.Join(dir, "config.toml"), nil
	case Claude:
		if os.Getenv("CLAUDE_CONFIG_DIR") == "" {
			dir = filepath.Dir(dir)
		}
		return filepath.Join(dir, ".claude.json"), nil
	case Gemini:
		return filepath.Join(dir, "settings.json"), nil
	case Copilot:
		return filepath.Join(filepath.Dir(dir), "mcp-config.json"), nil
	case OpenCode:
		if _, err := os.Lstat(filepath.Join(dir, "opencode.jsonc")); err == nil {
			return "", errors.New("existing opencode.jsonc requires manual goforj-router registration")
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		return filepath.Join(dir, "opencode.json"), nil
	default:
		return "", fmt.Errorf("unsupported client %q", a)
	}
}

// RouterConfig plans only the reserved router entry. User-customized entries are never replaced.
func (a Agent) RouterConfig(content []byte, install bool) (next []byte, present bool, err error) {
	server := MCPServerConfig{Name: routerName, Command: "forj"}
	args := server.Args()
	entry := map[string]any{"command": server.Command, "args": args}
	if a == Codex {
		var cfg struct {
			Servers map[string]any `toml:"mcp_servers"`
		}
		if err := toml.Unmarshal(content, &cfg); err != nil {
			return nil, false, err
		}
		value, ok := cfg.Servers[routerName]
		if ok && !sameEntry(value, entry) {
			return nil, true, errors.New("preserving customized goforj-router")
		}
		if ok == install {
			return content, ok, nil
		}
		next, err := updateTOMLServer(string(content), server, install)
		return []byte(next), ok, err
	}
	key := "mcpServers"
	switch a {
	case OpenCode:
		key = "mcp"
		entry = map[string]any{"type": "local", "command": append([]string{server.Command}, args...)}
	case Copilot:
		entry["type"] = "local"
		entry["tools"] = []string{"*"}
	}
	settings, servers, err := jsonServers(content, key)
	if err != nil {
		return nil, false, err
	}
	raw, ok := servers[routerName]
	if ok {
		var value any
		if err := json.Unmarshal(raw, &value); err != nil {
			return nil, true, err
		}
		if !sameEntry(value, entry) {
			return nil, true, errors.New("preserving customized goforj-router")
		}
	}
	if ok == install {
		return content, ok, nil
	}
	if install {
		servers[routerName], err = json.Marshal(entry)
	} else {
		delete(servers, routerName)
	}
	if err != nil {
		return nil, ok, err
	}
	if len(servers) == 0 {
		delete(settings, key)
	} else {
		settings[key], err = json.Marshal(servers)
		if err != nil {
			return nil, ok, err
		}
	}
	if len(settings) == 0 {
		return nil, ok, nil
	}
	next, err = json.MarshalIndent(settings, "", "  ")
	return append(next, '\n'), ok, err
}

// sameEntry compares native tables with the exact settings installed by GoForj.
func sameEntry(actual, expected any) bool {
	got, err := json.Marshal(actual)
	want, other := json.Marshal(expected)
	return err == nil && other == nil && bytes.Equal(got, want)
}
