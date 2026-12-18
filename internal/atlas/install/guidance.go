package install

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"goforj.dev/internal/atlas"
	"goforj.dev/internal/atlas/agents"
	"goforj.dev/internal/atlas/config"
	"goforj.dev/internal/atlas/guidelines"
	"goforj.dev/project"
	"gopkg.in/yaml.v3"
)

// ReconcileGuidanceResult records native instruction files whose managed projection changed.
type ReconcileGuidanceResult struct {
	Updated []string
	Removed []string
}

// InferAgentGuidance migrates only Atlas-owned legacy evidence into the durable Project setting.
func InferAgentGuidance(root string) (project.AgentGuidance, error) {
	if _, err := os.Stat(config.FilePath(root)); err == nil {
		cfg, err := config.Load(root)
		if err != nil {
			return "", fmt.Errorf("load Atlas state: %w", err)
		}
		if cfg.Features.Guidelines {
			return project.AgentGuidanceBaseline, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("inspect Atlas state: %w", err)
	}
	for _, agent := range agents.Builtins() {
		present, err := nativeGuidancePresent(agent.GuidelinesPath(root))
		if err != nil {
			return "", fmt.Errorf("inspect %s guidance: %w", agent.Name(), err)
		}
		if present {
			return project.AgentGuidanceBaseline, nil
		}
	}
	return project.AgentGuidanceNone, nil
}

// nativeGuidancePresent distinguishes the managed baseline from a Project's own instructions.
func nativeGuidancePresent(path string) (bool, error) {
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return guidelines.HasMarkerBlock(string(content))
}

// ReconcileAgentGuidance projects the canonical Atlas baseline only into committed native targets.
func ReconcileAgentGuidance(root string, selection project.AgentGuidance) (ReconcileGuidanceResult, error) {
	if !selection.Valid() {
		return ReconcileGuidanceResult{}, fmt.Errorf("unsupported agent guidance %q", selection)
	}
	targets, skills, err := guidanceTargets(root)
	if err != nil {
		return ReconcileGuidanceResult{}, err
	}
	plan, err := planNativeGuidance(root, selection, targets, skills)
	if err != nil {
		return ReconcileGuidanceResult{}, err
	}
	return plan.apply(false)
}

// SetAgentGuidance persists a render selection and updates the Project's configured targets.
func SetAgentGuidance(root string, selection project.AgentGuidance) (ReconcileGuidanceResult, error) {
	targets, skills, err := guidanceTargets(root)
	if err != nil {
		return ReconcileGuidanceResult{}, err
	}
	cfg, err := loadGuidanceConfig(root)
	if err != nil {
		return ReconcileGuidanceResult{}, err
	}
	return applyGuidance(root, cfg, selection, targets, skills, false)
}

// loadGuidanceConfig checks the Project policy before installation writes any agent files.
func loadGuidanceConfig(root string) (*project.Config, error) {
	cfg, err := project.LoadProjectConfigAt(root)
	if err != nil {
		return nil, fmt.Errorf("load Project configuration: %w", err)
	}
	return cfg, nil
}

// frameworkGuidance maps the Atlas feature selection to the policy used by the renderer.
func frameworkGuidance(enabled bool) project.AgentGuidance {
	if enabled {
		return project.AgentGuidanceBaseline
	}
	return project.AgentGuidanceNone
}

// applyGuidance validates targets before publishing the render policy and projecting native files.
func applyGuidance(root string, cfg *project.Config, selection project.AgentGuidance, targets []string, skills, dryRun bool) (ReconcileGuidanceResult, error) {
	plan, err := planGuidance(root, cfg, selection, targets, skills)
	if err != nil {
		return ReconcileGuidanceResult{}, err
	}
	return plan.apply(dryRun)
}

// guidanceEdit contains a complete replacement or a deletion of a managed file.
type guidanceEdit struct {
	path    string
	content []byte
	mode    fs.FileMode
	remove  bool
}

// guidancePlan lists the validated changes shared by previews and live updates.
type guidancePlan []guidanceEdit

// planGuidance checks the Project and all native files before an install can change any managed state.
func planGuidance(root string, cfg *project.Config, selection project.AgentGuidance, targets []string, skills bool) (guidancePlan, error) {
	if !selection.Valid() {
		return nil, fmt.Errorf("unsupported agent guidance %q", selection)
	}
	selected, err := validatedGuidanceTargets(targets)
	if err != nil {
		return nil, err
	}
	plan, err := planNativeGuidance(root, selection, selected, skills)
	if err != nil {
		return nil, err
	}
	if cfg.Render.AgentGuidance == selection && cfg.Render.HasAgentGuidance() {
		return plan, nil
	}
	edit, err := planProjectGuidanceConfig(filepath.Join(root, ".goforj.yml"), selection)
	if err != nil {
		return nil, err
	}
	return append(guidancePlan{edit}, plan...), nil
}

// apply reports the same changes for preview and execution.
func (plan guidancePlan) apply(dryRun bool) (ReconcileGuidanceResult, error) {
	var result ReconcileGuidanceResult
	for _, edit := range plan {
		if !dryRun {
			var err error
			if edit.remove {
				err = os.Remove(edit.path)
			} else {
				if err = os.MkdirAll(filepath.Dir(edit.path), 0o755); err == nil {
					err = writeGuidanceAtomically(edit.path, edit.content, edit.mode)
				}
			}
			if err != nil {
				return result, fmt.Errorf("apply guidance to %s: %w", edit.path, err)
			}
		}
		result.Updated = append(result.Updated, edit.path)
		if edit.remove {
			result.Removed = append(result.Removed, edit.path)
		}
	}
	return result, nil
}

// planNativeGuidance reads every target before publishing a change to any agent.
func planNativeGuidance(root string, selection project.AgentGuidance, targets []string, skills bool) (guidancePlan, error) {
	content := composeProjectGuidance(root)
	var plan guidancePlan
	// Multiple clients can own a single AGENTS.md. Plan each path only once.
	paths := map[string]bool{}
	for _, agent := range agents.Builtins() {
		path := agent.GuidelinesPath(root)
		paths[path] = paths[path] || slices.Contains(targets, agent.Name())
	}
	for _, agent := range agents.Builtins() {
		path := agent.GuidelinesPath(root)
		enabled, ok := paths[path]
		if !ok {
			continue
		}
		delete(paths, path)
		selected := selection == project.AgentGuidanceBaseline && enabled
		existing, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		current := string(existing)
		instructions := content
		if agent == agents.Copilot {
			instructions = strings.ReplaceAll(content, "](.goforj/go-style/", "](../.goforj/go-style/")
		}
		next, err := guidelines.UpdateMarkerBlock(current, instructions, selected)
		if err != nil {
			return nil, fmt.Errorf("reconcile %s guidance (%s): %w", agent.Name(), path, err)
		}
		if next == current {
			continue
		}
		mode := fs.FileMode(0o644)
		if info, err := os.Stat(path); err == nil {
			mode = info.Mode().Perm()
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		plan = append(plan, guidanceEdit{path: path, content: []byte(next), mode: mode, remove: next == ""})
	}
	style, err := planGoStyle(root, selection == project.AgentGuidanceBaseline || skills)
	if err != nil {
		return nil, err
	}
	return append(plan, style...), nil
}

// composeProjectGuidance adds GoForj's upgrade entry point to the shared Atlas baseline.
func composeProjectGuidance(root string) string {
	return strings.TrimRight(guidelines.Compose(atlas.Project(root)), "\n") + "\n\n## After cloning\n\nIf `.env` is missing, let `forj build` initialize it with fresh local keys. Continue with local instructions and installed skills when MCP is unavailable. To troubleshoot a configured Atlas installation, use `forj atlas:doctor`. When restoring agent files is part of the task, run `forj atlas:update` and start a new session.\n\n## Upgrading GoForj\n\n" +
		"For a framework upgrade, use `.ai/skills/upgrading-goforj/SKILL.md` if present, or follow the [GoForj upgrade guide](https://goforj.dev/getting-started/upgrading). " +
		"Start by inspecting the Project with the target CLI's `forj render --plan`. " +
		"Check the target tag's `UPGRADING.md` for changes to environment defaults that the render plan can miss. For database upgrades, read the goforj-orm skill and the target tag’s `docs/upgrades/orm.md` before changing database resources or auth.\n"
}

// validatedGuidanceTargets rejects unsupported projections before callers mutate durable project state.
func validatedGuidanceTargets(targets []string) ([]string, error) {
	selectedTargets := slices.Clone(targets)
	slices.Sort(selectedTargets)
	selectedTargets = slices.Compact(selectedTargets)
	for _, name := range selectedTargets {
		if _, ok := agents.ByName(name); !ok {
			return nil, fmt.Errorf("Atlas guidance selects unsupported agent %q", name)
		}
	}
	return selectedTargets, nil
}

// guidanceTargets uses committed Atlas selection and a stable Codex fallback instead of host discovery.
func guidanceTargets(root string) ([]string, bool, error) {
	if _, err := os.Stat(config.FilePath(root)); errors.Is(err, os.ErrNotExist) {
		return []string{"codex"}, false, nil
	} else if err != nil {
		return nil, false, fmt.Errorf("inspect Atlas state: %w", err)
	}
	cfg, err := config.Load(root)
	if err != nil {
		return nil, false, fmt.Errorf("load Atlas state: %w", err)
	}
	if len(cfg.Agents) == 0 {
		return []string{"codex"}, cfg.Features.Skills, nil
	}
	targets := slices.Clone(cfg.Agents)
	slices.Sort(targets)
	targets = slices.Compact(targets)
	for _, name := range targets {
		if _, ok := agents.ByName(name); !ok {
			return nil, false, fmt.Errorf("Atlas state selects unsupported agent %q", name)
		}
	}
	return targets, cfg.Features.Skills, nil
}

// writeGuidanceAtomically prevents an interrupted projection from publishing partial native instructions.
func writeGuidanceAtomically(path string, content []byte, mode fs.FileMode) error {
	temporary, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := temporary.Chmod(mode.Perm()); err != nil {
		_ = temporary.Close()
		return err
	}
	if _, err := temporary.Write(content); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporaryPath, path)
}

// planProjectGuidanceConfig edits only the policy field so installing Atlas cannot consume pending Project migrations.
func planProjectGuidanceConfig(path string, selection project.AgentGuidance) (guidanceEdit, error) {
	f, err := os.Open(path)
	if err != nil {
		return guidanceEdit{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return guidanceEdit{}, err
	}
	decoder := yaml.NewDecoder(f)
	var document yaml.Node
	if err := decoder.Decode(&document); err != nil {
		return guidanceEdit{}, err
	}
	mapping := document.Content[0]
	if mapping.ShortTag() == "!!null" {
		*mapping = yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	}
	// A Project can inherit its entire render mapping through a YAML merge key.
	var inherited struct {
		Render map[string]any `yaml:"render"`
	}
	if err := mapping.Decode(&inherited); err != nil {
		return guidanceEdit{}, err
	}
	render := mappingField(mapping, "render")
	// Atlas gives an inherited render mapping its own value before changing the policy.
	// The Project loader reads legacy migration keys directly from this mapping.
	if render.Kind == 0 || render.Kind == yaml.AliasNode || render.ShortTag() == "!!null" {
		if err := render.Encode(inherited.Render); err != nil {
			return guidanceEdit{}, err
		}
	}
	field := mappingField(render, "agent_guidance")
	field.Kind, field.Tag, field.Value, field.Alias = yaml.ScalarNode, "!!str", string(selection), nil
	var content bytes.Buffer
	encoder := yaml.NewEncoder(&content)
	encoder.SetIndent(2)
	for {
		if err := encoder.Encode(&document); err != nil {
			return guidanceEdit{}, err
		}
		document = yaml.Node{}
		if err := decoder.Decode(&document); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return guidanceEdit{}, err
		}
	}
	if err := encoder.Close(); err != nil {
		return guidanceEdit{}, err
	}
	return guidanceEdit{path: path, content: content.Bytes(), mode: info.Mode().Perm()}, nil
}

// mappingField returns a direct YAML value, adding a key for an explicit override when absent.
func mappingField(mapping *yaml.Node, key string) *yaml.Node {
	for i := 0; i < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}
	value := &yaml.Node{}
	mapping.Content = append(mapping.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, value)
	return value
}
