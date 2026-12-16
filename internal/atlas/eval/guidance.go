package eval

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"goforj.dev/internal/atlas/guidelines"
	"goforj.dev/internal/atlas/project"
	"goforj.dev/internal/atlas/skills"
)

// ProjectGuidanceResolver composes treatments from the exact prepared Project rather than caller-supplied facts.
type ProjectGuidanceResolver struct{}

// Resolve discovers the prepared Project and delegates to the canonical profile composer.
func (ProjectGuidanceResolver) Resolve(ctx context.Context, profileName string, preparation PreparationResult) (Guidance, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return Guidance{}, err
	}
	if strings.TrimSpace(preparation.ProjectRoot) == "" {
		return Guidance{}, fmt.Errorf("prepared Project root is required")
	}
	facts, err := project.Discover(preparation.ProjectRoot)
	if err != nil {
		return Guidance{}, fmt.Errorf("discover prepared Project: %w", err)
	}
	guidance, err := ResolveProjectGuidance(profileName, facts)
	if err != nil || len(guidance.Skills) == 0 {
		return guidance, err
	}
	projectSkills, err := skills.ProjectSkills(preparation.ProjectRoot)
	if err != nil {
		return Guidance{}, fmt.Errorf("discover prepared Project skills: %w", err)
	}
	for _, skill := range projectSkills {
		guidance.Skills = append(guidance.Skills, skill.Name)
	}
	sort.Strings(guidance.Skills)
	return guidance, nil
}

// ResolveProjectGuidance creates one immutable treatment from the canonical Atlas guidance composer.
func ResolveProjectGuidance(profile string, facts project.Project) (Guidance, error) {
	name := strings.TrimSpace(profile)
	if !SupportedGuidanceProfile(name) {
		return Guidance{}, fmt.Errorf("unknown evaluation guidance profile %q", profile)
	}
	guidance := Guidance{Profile: name, Files: map[string][]byte{}}
	if name == GuidanceProfileNone {
		return guidance, nil
	}
	guidance.Files = guidelines.GoStyleFiles()
	guidance.Files["AGENTS.md"] = []byte(strings.TrimSpace(guidelines.Compose(facts)) + "\n")
	if name == GuidanceProfileAgentsSkills || name == GuidanceProfileAtlas {
		guidance.Skills = skills.RecommendedNames(facts)
	}
	if name == GuidanceProfileAtlas {
		guidance.MCP = []string{"goforj-atlas"}
	}
	return guidance, nil
}
