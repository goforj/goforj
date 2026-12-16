package install

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"goforj.dev/internal/atlas/agents"
	"goforj.dev/internal/atlas/config"
	atlasdocs "goforj.dev/internal/atlas/docs"
	"goforj.dev/internal/atlas/project"
	"goforj.dev/internal/atlas/skills"
)

// StatusOptions controls Atlas install status inspection.
type StatusOptions struct {
	Root    string
	Project project.Project
	Docs    atlasdocs.Provider
	Agents  []agents.Agent
}

// StatusResult describes whether Atlas is installed, current, and aligned.
type StatusResult struct {
	Installed     bool          `json:"installed"`
	Project       string        `json:"project,omitempty"`
	CLIVersion    string        `json:"cli_version,omitempty"`
	GoForjVersion string        `json:"goforj_version,omitempty"`
	DocsVersion   string        `json:"docs_version,omitempty"`
	DocsRevision  string        `json:"docs_revision,omitempty"`
	Agents        []AgentStatus `json:"agents,omitempty"`
	Skills        SkillStatus   `json:"skills"`
	Warnings      []string      `json:"warnings,omitempty"`
}

// AgentStatus describes one agent's Atlas install state.
type AgentStatus struct {
	Name              string `json:"name"`
	Configured        bool   `json:"configured"`
	GuidelinesPresent bool   `json:"guidelines_present"`
	MCPPresent        bool   `json:"mcp_present"`
	SkillsPresent     bool   `json:"skills_present"`
}

// SkillStatus describes generated Atlas skill freshness.
type SkillStatus struct {
	Expected int      `json:"expected"`
	Present  int      `json:"present"`
	Stale    bool     `json:"stale"`
	Missing  []string `json:"missing,omitempty"`
}

// Status inspects local Atlas installation state without modifying files.
func Status(ctx context.Context, opts StatusOptions) (StatusResult, error) {
	if len(opts.Agents) == 0 {
		opts.Agents = agents.Builtins()
	}
	if opts.Root == "" {
		opts.Root = opts.Project.Root
	}
	if opts.Project.Root == "" {
		opts.Project.Root = opts.Root
	}
	opts.Project = opts.Project.WithDiscoveredDefaults()
	cfg, err := config.Load(opts.Root)
	if err != nil {
		return StatusResult{}, err
	}

	manifest := atlasdocs.Manifest{}
	if opts.Docs != nil {
		manifest, _ = opts.Docs.Manifest(ctx)
	}

	result := StatusResult{
		Installed:     configExists(opts.Root),
		Project:       opts.Project.Name,
		CLIVersion:    opts.Project.CLIVersion,
		GoForjVersion: opts.Project.GoForjVersion,
		DocsVersion:   manifest.Version,
		DocsRevision:  manifest.Revision,
		Skills:        skillStatus(opts.Root, opts.Agents, cfg, opts.Project),
	}
	for _, agent := range opts.Agents {
		configured := slices.Contains(cfg.Agents, agent.Name())
		mcpPresent, err := agents.ProjectMCPConfigured(agent, opts.Root)
		if configured && cfg.Features.MCP && err != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("Cannot read %s MCP configuration: %v", agent.Name(), err))
		}
		guidancePresent, err := nativeGuidancePresent(agent.GuidelinesPath(opts.Root))
		if configured && cfg.Features.Guidelines && err != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("Cannot read %s guidance: %v", agent.Name(), err))
		}
		result.Agents = append(result.Agents, AgentStatus{
			Name:              agent.Name(),
			Configured:        configured,
			GuidelinesPresent: guidancePresent,
			MCPPresent:        mcpPresent,
			SkillsPresent:     allGeneratedSkillsExist(opts.Root, agent, skills.RecommendedNames(opts.Project)),
		})
	}
	if !result.Installed {
		result.Warnings = append(result.Warnings, "Atlas project config is missing. Run forj atlas:install.")
	}
	if result.Installed && (cfg.Features.Guidelines || cfg.Features.Skills) {
		if plan, err := planGoStyle(opts.Root, true); err != nil {
			result.Warnings = append(result.Warnings, "Google Go Style: "+err.Error())
		} else if len(plan) > 0 {
			result.Warnings = append(result.Warnings, "Google Go Style reference is missing or stale. Run forj atlas:update.")
		}
	}
	if result.Skills.Stale {
		result.Warnings = append(result.Warnings, "Installed skill list differs from the current Atlas catalog. Run forj atlas:update.")
	}
	for _, agent := range result.Agents {
		if agent.Configured && cfg.Features.MCP && !agent.MCPPresent {
			result.Warnings = append(result.Warnings, "The "+agent.Name+" configuration does not enable the Project launcher forj atlas:mcp. Run forj atlas:update to restore it.")
		}
		missingConfiguredSurface := (cfg.Features.Guidelines && !agent.GuidelinesPresent) ||
			(cfg.Features.Skills && !agent.SkillsPresent)
		if agent.Configured && missingConfiguredSurface {
			result.Warnings = append(result.Warnings, "Configured agent "+agent.Name+" is missing one or more Atlas files.")
		}
	}
	return result, nil
}

// allGeneratedSkillsExist verifies the complete recommended skill set for one configured adapter.
func allGeneratedSkillsExist(root string, agent agents.Agent, names []string) bool {
	if len(names) == 0 {
		return true
	}
	for _, name := range names {
		if !generatedSkillExists(root, agent, name) {
			return false
		}
	}
	return true
}

// skillStatus compares installed agent projections with the Project's current recommendations.
func skillStatus(root string, agentList []agents.Agent, cfg config.Config, p project.Project) SkillStatus {
	if !cfg.Features.Skills {
		return SkillStatus{}
	}
	names := skills.RecommendedNames(p)
	configured := []agents.Agent{}
	seen := map[string]bool{}
	for _, agent := range agentList {
		if slices.Contains(cfg.Agents, agent.Name()) && !seen[agent.SkillsPath(root)] {
			seen[agent.SkillsPath(root)] = true
			configured = append(configured, agent)
		}
	}
	status := SkillStatus{Expected: len(names) * len(configured), Stale: !slices.Equal(cfg.Skills, names)}
	if len(configured) == 0 {
		return status
	}
	for _, agent := range configured {
		for _, name := range names {
			if generatedSkillExists(root, agent, name) {
				status.Present++
			} else if len(configured) == 1 {
				status.Missing = append(status.Missing, name)
			} else {
				status.Missing = append(status.Missing, agent.Name()+"/"+name)
			}
		}
	}
	if len(status.Missing) > 0 {
		status.Stale = true
	}
	return status
}

// generatedSkillExists checks the skill's native path for the selected agent.
func generatedSkillExists(root string, agent agents.Agent, name string) bool {
	switch agent {
	case agents.Copilot:
		return fileExists(filepath.Join(agent.SkillsPath(root), name+".instructions.md"))
	default:
		return fileExists(filepath.Join(agent.SkillsPath(root), name, "SKILL.md"))
	}
}

// configExists reports whether the Project has recorded an Atlas installation.
func configExists(root string) bool {
	return fileExists(config.FilePath(root))
}

// fileExists reports whether the installed path can be inspected.
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
