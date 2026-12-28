package skills

import (
	"strings"

	"goforj.dev/internal/atlas/project"
)

// Recommended returns the built-in skills enabled for a project.
func Recommended(p project.Project) []Skill {
	if p.Name == "" && len(p.Components) == 0 && p.FrontendKit == "" {
		return Catalog()
	}
	enabled := map[string]bool{
		"goforj-orm":                    true,
		"goforj-catalog-search":         true,
		"goforj-feature-rollouts":       true,
		"goforj-app-architecture":       true,
		"goforj-app-registration":       true,
		"goforj-make-commands":          true,
		"goforj-go-package-design":      true,
		"goforj-runtime-workflows":      true,
		"goforj-testing-and-validation": true,
		"goforj-wire-repair":            true,
		"goforj-debug-runtime":          true,
		"goforj-multi-app-change":       len(p.Apps) > 1,
		"goforj-validate-change":        true,
		"goforj-notification-delivery":  true,
	}
	for _, guide := range FrameworkGuides() {
		enabled[guide.Name] = true
	}
	if hasAnyComponent(p, "authorization", "rbac") {
		enabled["goforj-authorization"] = true
	}
	if hasComponent(p, "web-api") || hasComponent(p, "web-ui") {
		enabled["goforj-add-http-route"] = true
	}
	if hasComponent(p, "cli") {
		enabled["goforj-add-app-command"] = true
	}
	if hasComponent(p, "jobs") {
		enabled["goforj-add-job"] = true
	}
	if hasComponent(p, "scheduler") {
		enabled["goforj-add-schedule"] = true
	}
	if hasComponent(p, "events") {
		enabled["goforj-add-event-workflow"] = true
	}
	if hasAnyComponent(p, "database", "cache", "storage") {
		enabled["goforj-database-and-data-access"] = true
		enabled["goforj-migrations"] = true
		enabled["goforj-add-data-resource"] = true
	}
	if hasAnyComponent(p, "metrics", "observability") {
		enabled["goforj-observability"] = true
	}
	if name, component, _ := starterKit(p.FrontendKit); name != "" {
		enabled[name] = true
		enabled[component] = true
		for _, workflow := range frontendSkills {
			enabled[workflow.Name] = true
		}
	}

	out := []Skill{}
	for _, skill := range Catalog() {
		if enabled[skill.Name] {
			out = append(out, skill)
		}
	}
	return out
}

// RecommendedNames returns the project-enabled skill names.
func RecommendedNames(p project.Project) []string {
	skills := Recommended(p)
	names := make([]string, 0, len(skills))
	for _, skill := range skills {
		names = append(names, skill.Name)
	}
	return names
}

// hasAnyComponent selects guidance that applies to any of the listed Project components.
func hasAnyComponent(p project.Project, parts ...string) bool {
	for _, part := range parts {
		if hasComponent(p, part) {
			return true
		}
	}
	return false
}

// hasComponent matches configured components for skill selection.
func hasComponent(p project.Project, part string) bool {
	part = strings.ToLower(part)
	for _, component := range p.Components {
		if strings.Contains(strings.ToLower(component), part) {
			return true
		}
	}
	return false
}

// StarterKitGuidance keeps the installed skill, Project instructions and MCP plan on the same kit.
func StarterKitGuidance(kit string) (name, guidance string) {
	name, _, guidance = starterKit(kit)
	return name, guidance
}

// starterKit resolves aliases before selecting the native implementation skill.
func starterKit(kit string) (name, component, guidance string) {
	switch strings.ToLower(strings.TrimSpace(kit)) {
	case "vue":
		return "goforj-vue-starter-kit", "goforj-shadcn-vue", vueDesign
	case "react":
		return "goforj-react-starter-kit", "goforj-shadcn-react", reactDesign
	case "templ", "templ-htmx", "templ_htmx", "htmx":
		return "goforj-templ-htmx-starter-kit", "goforj-templ-components", templDesign
	default:
		return "", "", ""
	}
}
