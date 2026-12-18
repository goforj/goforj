package install

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"

	"goforj.dev/internal/atlas"
	"goforj.dev/internal/atlas/agents"
	"goforj.dev/internal/atlas/config"
	"goforj.dev/internal/atlas/project"
	"goforj.dev/internal/atlas/skills"
)

// Options controls an Atlas install or update run.
type Options struct {
	Root       string
	Project    project.Project
	Agents     []string
	AllAgents  bool
	Discover   bool
	Guidelines *bool
	Skills     *bool
	MCP        *bool
	DryRun     bool
}

// Result describes the files and agents touched during install.
type Result struct {
	MCP    bool
	Agents []string
	Files  []string
}

// Installer installs Atlas project guidance and agent configuration.
type Installer struct {
	Agents []agents.Agent
}

// NewInstaller creates an Installer with built-in agents when none are provided.
func NewInstaller(adapters ...agents.Agent) Installer {
	if len(adapters) == 0 {
		adapters = agents.Builtins()
	}
	return Installer{Agents: adapters}
}

// Install applies explicit selections and uses all surfaces when none are specified.
func (i Installer) Install(ctx context.Context, opts Options) (Result, error) {
	return i.apply(ctx, opts, false)
}

// Update keeps committed agents and surfaces unless the caller selects replacements.
func (i Installer) Update(ctx context.Context, opts Options) (Result, error) {
	return i.apply(ctx, opts, true)
}

// apply uses the same ownership record for installing, refreshing, and pruning agent files.
func (i Installer) apply(ctx context.Context, opts Options, update bool) (Result, error) {
	if strings.TrimSpace(opts.Root) == "" {
		opts.Root = "."
	}
	if opts.Project.Root == "" {
		opts.Project = atlas.Project(opts.Root)
	}
	var prior *config.Config
	if _, err := os.Stat(config.FilePath(opts.Root)); err == nil {
		loaded, err := config.Load(opts.Root)
		if err != nil {
			return Result{}, err
		}
		prior = &loaded
	} else if !os.IsNotExist(err) {
		return Result{}, err
	}

	features := config.Features{}
	if update && prior != nil {
		features = prior.Features
		if !opts.AllAgents && !opts.Discover && len(opts.Agents) == 0 {
			opts.Agents = prior.Agents
		}
	} else if opts.Guidelines == nil && opts.Skills == nil && opts.MCP == nil {
		features = config.Features{Guidelines: true, Skills: true, MCP: true}
	}
	if opts.Guidelines != nil {
		features.Guidelines = *opts.Guidelines
	}
	if opts.Skills != nil {
		features.Skills = *opts.Skills
	}
	if opts.MCP != nil {
		features.MCP = *opts.MCP
	}
	opts.Project = opts.Project.WithDiscoveredDefaults()
	selected, err := i.selectAgents(ctx, opts)
	if err != nil {
		return Result{}, err
	}

	projectConfig, err := loadGuidanceConfig(opts.Root)
	if err != nil {
		return Result{}, err
	}
	result := Result{MCP: features.MCP}
	for _, agent := range selected {
		result.Agents = append(result.Agents, agent.Name())
	}
	guidance, err := planGuidance(opts.Root, projectConfig, frameworkGuidance(features.Guidelines), result.Agents, features.Skills)
	if err != nil {
		return Result{}, err
	}
	mcp, err := planLaunchers(opts.Root, selected, result.Agents, features.MCP, prior)
	if err != nil {
		return Result{}, err
	}
	previousSkills := []string{}
	if prior != nil {
		previousSkills = prior.Skills
		for _, agent := range selected {
			if !slices.Contains(prior.Agents, agent.Name()) {
				continue
			}
			removed, err := removeAgentSurfaces(
				agent,
				*prior,
				agentRemovalOptions{
					Root:      opts.Root,
					MCP:       mcp[agent.Name()],
					RemoveMCP: prior.Features.MCP && !features.MCP,
					Skills:    prior.Features.Skills && !features.Skills,
					DryRun:    opts.DryRun,
				},
			)
			if err != nil {
				return Result{}, err
			}
			result.Files = append(result.Files, removed...)
		}
	}

	if features.Skills {
		path, err := refreshUpgradeSkill(opts.Root, opts.DryRun)
		if err != nil {
			return result, err
		}
		if path != "" {
			result.Files = append(result.Files, path)
		}
	}
	skillRoots := map[string]bool{}
	for _, agent := range selected {
		if features.MCP {
			if !opts.DryRun {
				if err := mcp[agent.Name()].Apply(); err != nil {
					return Result{}, err
				}
			}
			result.Files = append(result.Files, agent.MCPConfigPath(opts.Root))
		}
		if features.Skills && !skillRoots[agent.SkillsPath(opts.Root)] {
			skillRoots[agent.SkillsPath(opts.Root)] = true
			paths, err := skills.Write(skills.WriteOptions{
				Root: opts.Root, Agent: agent, Project: opts.Project,
				IncludePrompts: true, DryRun: opts.DryRun,
				PreviousSkills: previousSkills, PreviousFiles: previousGeneratedFiles(prior, agent),
			})
			if err != nil {
				return Result{}, err
			}
			result.Files = append(result.Files, paths...)
		}
	}

	cfg := config.Default()
	if prior != nil {
		cfg = *prior
	}
	cfg.Features = features
	if cfg.GeneratedFiles == nil {
		cfg.GeneratedFiles = map[string][]string{}
	}
	if prior != nil {
		for _, name := range prior.Agents {
			if slices.Contains(result.Agents, name) {
				continue
			}
			delete(cfg.GeneratedFiles, name)
			agent, ok := agents.ByName(name)
			if !ok {
				continue
			}
			removed, err := removeAgentSurfaces(agent, *prior, agentRemovalOptions{
				Root:      opts.Root,
				MCP:       mcp[name],
				RemoveMCP: prior.Features.MCP,
				Skills:    prior.Features.Skills && !skillRoots[agent.SkillsPath(opts.Root)],
				DryRun:    opts.DryRun,
			})
			if err != nil {
				return Result{}, err
			}
			result.Files = append(result.Files, removed...)
		}
	}
	cfg.Agents = result.Agents
	cfg.Version = config.CurrentVersion
	cfg.Skills = skills.RecommendedNames(opts.Project)
	cfg.LastDiscovered.Apps = appNames(opts.Project)
	cfg.LastDiscovered.Components = slices.Clone(opts.Project.Components)
	for _, agent := range selected {
		paths := append(cfg.GeneratedFiles[agent.Name()], resultFilesForAgent(opts.Root, agent, result.Files)...)
		paths = enabledSurfacePaths(opts.Root, agent, cfg.Features, paths)
		cfg.GeneratedFiles[agent.Name()] = existingRelativePaths(opts.Root, paths)
	}
	result.Files = append(result.Files, config.FilePath(opts.Root))
	applied, err := guidance.apply(opts.DryRun)
	if err != nil {
		return result, err
	}
	result.Files = append(result.Files, applied.Updated...)
	if !opts.DryRun {
		if err := config.Save(opts.Root, cfg); err != nil {
			return result, err
		}
	}
	return result, nil
}

// planLaunchers validates every affected agent file before installation changes guidance, skills, or MCP configuration.
func planLaunchers(root string, selected []agents.Agent, names []string, enabled bool, prior *config.Config) (map[string]agents.MCPConfigEdit, error) {
	edits := make(map[string]agents.MCPConfigEdit)
	toPlan := slices.Clone(selected)
	if prior != nil {
		for _, name := range prior.Agents {
			if agent, ok := agents.ByName(name); ok && !slices.Contains(names, name) {
				toPlan = append(toPlan, agent)
			}
		}
	}
	for _, agent := range toPlan {
		keep := slices.Contains(names, agent.Name())
		install := keep && enabled
		owned := prior != nil && prior.Features.MCP && slices.Contains(prior.Agents, agent.Name())
		if !install && !owned {
			continue
		}
		edit, err := agents.PlanMCPConfig(agent, root, agents.DefaultMCPServerConfig(), install)
		if err != nil {
			return nil, err
		}
		edits[agent.Name()] = edit
	}
	return edits, nil
}

// selectAgents keeps non-interactive installs deterministic while still honoring existing project files.
func (i Installer) selectAgents(ctx context.Context, opts Options) ([]agents.Agent, error) {
	if opts.AllAgents {
		return slices.Clone(i.Agents), nil
	}

	if len(opts.Agents) > 0 {
		selected := make([]agents.Agent, 0, len(opts.Agents))
		for _, name := range opts.Agents {
			agent, ok := agents.ByName(name)
			if !ok {
				return nil, fmt.Errorf("unknown agent %q", name)
			}
			if !slices.ContainsFunc(selected, func(existing agents.Agent) bool { return existing.Name() == agent.Name() }) {
				selected = append(selected, agent)
			}
		}
		return selected, nil
	}

	selected := []agents.Agent{}
	if !opts.Discover {
		for _, agent := range i.Agents {
			if agent.DetectProject(opts.Root) {
				selected = append(selected, agent)
			}
		}
	}
	if len(selected) > 0 {
		return selected, nil
	}
	for _, agent := range i.Agents {
		if agent.DetectSystem(ctx) {
			return []agents.Agent{agent}, nil
		}
	}
	for _, agent := range i.Agents {
		if agent == agents.Codex {
			return []agents.Agent{agent}, nil
		}
	}
	if len(i.Agents) > 0 {
		return []agents.Agent{i.Agents[0]}, nil
	}
	return nil, fmt.Errorf("no Atlas agent adapters are available")
}

// appNames snapshots discovered app names into project-owned Atlas config.
func appNames(p project.Project) []string {
	apps := p.WithDiscoveredDefaults().Apps
	names := make([]string, 0, len(apps))
	for _, app := range apps {
		names = append(names, app.Name)
	}
	return names
}

// previousGeneratedFiles transfers skill ownership when switching clients that share a directory.
func previousGeneratedFiles(cfg *config.Config, agent agents.Agent) []string {
	if cfg == nil {
		return nil
	}
	var paths []string
	for _, name := range cfg.Agents {
		if previous, ok := agents.ByName(name); ok && previous.SkillsPath("") == agent.SkillsPath("") {
			paths = append(paths, cfg.GeneratedFiles[name]...)
		}
	}
	return paths
}
