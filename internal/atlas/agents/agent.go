package agents

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Agent identifies a supported client and its Project file conventions.
type Agent string

const (
	// Codex configures OpenAI Codex.
	Codex Agent = "codex"
	// Claude configures Claude Code.
	Claude Agent = "claude"
	// Copilot configures GitHub Copilot in VS Code.
	Copilot Agent = "copilot"
	// Gemini configures Gemini CLI.
	Gemini Agent = "gemini"
	// OpenCode shares the standard Project instructions and skills with Codex.
	OpenCode Agent = "opencode"
)

type layout struct {
	displayName string
	projectDir  string
	guidelines  string
	skills      string
	mcp         string
}

var layouts = map[Agent]layout{
	Codex:    {displayName: "Codex", projectDir: ".codex", guidelines: "AGENTS.md", skills: ".agents/skills", mcp: ".codex/config.toml"},
	Claude:   {displayName: "Claude Code", projectDir: ".claude", guidelines: "CLAUDE.md", skills: ".claude/skills", mcp: ".mcp.json"},
	Copilot:  {displayName: "GitHub Copilot", projectDir: ".vscode", guidelines: ".github/copilot-instructions.md", skills: ".github/instructions", mcp: ".vscode/mcp.json"},
	OpenCode: {displayName: "OpenCode", projectDir: ".opencode", guidelines: "AGENTS.md", skills: ".agents/skills", mcp: "opencode.json"},
	Gemini:   {displayName: "Gemini CLI", projectDir: ".gemini", guidelines: "GEMINI.md", skills: ".gemini/skills", mcp: ".gemini/settings.json"},
}

// Name returns the id stored in Atlas Project settings.
func (a Agent) Name() string { return string(a) }

// DisplayName returns the label shown in the Project setup wizard.
func (a Agent) DisplayName() string { return layouts[a].displayName }

// GuidelinesPath locates the instructions the client loads for this Project.
func (a Agent) GuidelinesPath(root string) string { return filepath.Join(root, layouts[a].guidelines) }

// SkillsPath locates the client's Project skills or instruction directory.
func (a Agent) SkillsPath(root string) string { return filepath.Join(root, layouts[a].skills) }

// MCPConfigPath locates the client's Project-level MCP configuration.
func (a Agent) MCPConfigPath(root string) string { return filepath.Join(root, layouts[a].mcp) }

// CopilotPromptsPath locates the VS Code workflow prompts installed alongside Copilot instructions.
func CopilotPromptsPath(root string) string { return filepath.Join(root, ".github", "prompts") }

// DetectProject reports whether native instructions or configuration identify the client in this Project.
func (a Agent) DetectProject(root string) bool {
	// A shared AGENTS.md alone cannot identify an OpenCode installation.
	if a == OpenCode {
		return dirExists(filepath.Join(root, ".opencode")) || fileExists(a.MCPConfigPath(root)) || fileExists(filepath.Join(root, "opencode.jsonc"))
	}
	if a == Codex && OpenCode.DetectProject(root) {
		return dirExists(filepath.Join(root, ".codex"))
	}
	return fileExists(a.GuidelinesPath(root)) || dirExists(filepath.Join(root, layouts[a].projectDir))
}

// DetectSystem checks the native installation signals used by the setup wizard.
func (a Agent) DetectSystem(context.Context) bool {
	home, err := os.UserHomeDir()
	if err == nil {
		if a == Copilot {
			return copilotInstalled(home)
		}
		if dirExists(filepath.Join(home, layouts[a].projectDir)) {
			return true
		}
	}
	if a == OpenCode {
		path, err := a.DiscoveryPath()
		if err == nil && dirExists(filepath.Dir(path)) {
			return true
		}
		_, err = exec.LookPath("opencode")
		return err == nil
	}
	if a == Gemini {
		_, err := exec.LookPath("gemini")
		return err == nil
	}
	return false
}

// copilotInstalled checks the extension directories used by stable and Insiders editions of VS Code.
func copilotInstalled(home string) bool {
	for _, root := range []string{filepath.Join(home, ".vscode", "extensions"), filepath.Join(home, ".vscode-insiders", "extensions")} {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if strings.HasPrefix(strings.ToLower(entry.Name()), "github.copilot-") {
				return true
			}
		}
	}
	return false
}

// ByName resolves a committed agent id against the supported native layouts.
func ByName(name string) (Agent, bool) {
	a := Agent(name)
	if _, ok := layouts[a]; !ok {
		return "", false
	}
	return a, true
}

// Builtins returns the clients in installation preference order.
func Builtins() []Agent { return []Agent{Codex, Claude, Copilot, Gemini, OpenCode} }

// DiscoveryPath resolves the native user-level instruction file independently of the current Project.
func (a Agent) DiscoveryPath() (string, error) {
	var env, dir, file string
	switch a {
	case Codex:
		env, dir, file = "CODEX_HOME", ".codex", "AGENTS.md"
	case OpenCode:
		env, dir, file = "XDG_CONFIG_HOME", ".config", filepath.Join("opencode", "AGENTS.md")
	case Claude:
		env, dir, file = "CLAUDE_CONFIG_DIR", ".claude", "CLAUDE.md"
	case Gemini:
		env, dir, file = "GEMINI_CLI_HOME", ".gemini", "GEMINI.md"
	case Copilot:
		env, dir, file = "COPILOT_HOME", ".copilot", filepath.Join("instructions", "goforj-atlas.instructions.md")
	default:
		return "", fmt.Errorf("unknown agent %q", a)
	}
	base := os.Getenv(env)
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, dir)
	} else if !filepath.IsAbs(base) {
		return "", fmt.Errorf("%s must be an absolute path", env)
	} else if a == Gemini {
		// Gemini overrides the parent home, while other clients override their configuration directory.
		base = filepath.Join(base, dir)
	}
	return filepath.Join(base, file), nil
}
