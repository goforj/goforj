package skills

import (
	"io"
	"os"
	"path/filepath"
	"strings"

	"goforj.dev/internal/atlas/agents"
	"goforj.dev/internal/atlas/project"
)

// WriteOptions controls how skills are synchronized for an agent.
type WriteOptions struct {
	Root           string
	Agent          agents.Agent
	Project        project.Project
	DryRun         bool
	IncludePrompts bool
	PreviousSkills []string
	PreviousFiles  []string
}

// projection describes one native skill file or Project-owned source directory.
type projection struct {
	path      string
	source    string
	content   string
	directory bool
}

// Write synchronizes the selected agent or previews the same built-in and Project-owned paths.
func Write(opts WriteOptions) ([]string, error) {
	overlays, err := ProjectSkills(opts.Root)
	if err != nil {
		return nil, err
	}
	plan, err := planSkills(opts, overlays)
	if err != nil {
		return nil, err
	}
	if !opts.DryRun {
		if err := prepareSkillDirectories(opts, overlays); err != nil {
			return nil, err
		}
	}
	var paths []string
	for _, file := range plan {
		if file.directory {
			if !opts.DryRun {
				if err := os.MkdirAll(file.path, 0o755); err != nil {
					return nil, err
				}
			}
			continue
		}
		if !opts.DryRun {
			if file.source != "" {
				err = copyFile(file.source, file.path)
			} else {
				err = agents.WriteNativeFile(file.path, []byte(file.content))
			}
			if err != nil {
				return nil, err
			}
		}
		paths = append(paths, file.path)
	}
	return paths, nil
}

// planSkills maps a Project skill's supporting files alongside its Markdown entrypoint.
func planSkills(opts WriteOptions, overlays []ProjectSkill) ([]projection, error) {
	root := opts.Agent.SkillsPath(opts.Root)
	isCopilot := opts.Agent == agents.Copilot
	var plan []projection
	for _, skill := range Recommended(opts.Project) {
		if skill.Name == "goforj-ui-quality-gates" {
			for _, file := range []string{"review.mjs", "tools-lock.json"} {
				content, err := reviewFiles.ReadFile("frontend/ui-quality-gates/" + file)
				if err != nil {
					return nil, err
				}
				plan = append(plan, projection{
					path:    filepath.Join(root, skill.Name, file),
					content: string(content),
				})
			}
		}
		if isCopilot {
			plan = append(plan, projection{path: filepath.Join(root, skill.Name+".instructions.md"), content: copilotInstruction(skill)})
		} else {
			plan = append(plan, projection{path: filepath.Join(root, skill.Name, "SKILL.md"), content: skillMarkdown(skill)})
		}
	}
	for _, skill := range overlays {
		switch {
		case isCopilot:
			plan = append(plan, projection{path: filepath.Join(root, skill.Name+".instructions.md"), source: skill.Path})
		case skill.File:
			plan = append(plan, projection{path: filepath.Join(root, filepath.Base(skill.Path)), source: skill.Path})
		default:
			source := filepath.Dir(skill.Path)
			err := filepath.WalkDir(source, func(path string, entry os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				rel, err := filepath.Rel(source, path)
				if err != nil {
					return err
				}
				plan = append(plan, projection{path: filepath.Join(root, skill.Name, rel), source: path, directory: entry.IsDir()})
				return nil
			})
			if err != nil {
				return nil, err
			}
		}
	}
	if isCopilot && opts.IncludePrompts {
		for _, prompt := range Prompts() {
			plan = append(plan, projection{path: filepath.Join(agents.CopilotPromptsPath(opts.Root), prompt.Name+".prompt.md"), content: copilotPrompt(prompt)})
		}
	}
	return plan, nil
}

// prepareSkillDirectories prunes prior managed output only after Project skill discovery has succeeded.
func prepareSkillDirectories(opts WriteOptions, overlays []ProjectSkill) error {
	if err := cleanRecordedFiles(opts); err != nil {
		return err
	}
	root := opts.Agent.SkillsPath(opts.Root)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	names := append([]string{}, opts.PreviousSkills...)
	for _, skill := range Recommended(opts.Project) {
		names = append(names, skill.Name)
	}
	for _, skill := range overlays {
		names = append(names, skill.Name)
	}
	suffix := ".md"
	if opts.Agent == agents.Gemini {
		if err := cleanLegacyGeminiGenerated(root, names); err != nil {
			return err
		}
	}
	if opts.Agent == agents.Copilot {
		suffix = ".instructions.md"
		if opts.IncludePrompts {
			prompts := agents.CopilotPromptsPath(opts.Root)
			if err := os.MkdirAll(prompts, 0o755); err != nil {
				return err
			}
			if err := cleanGenerated(prompts, ".prompt.md", promptNames()); err != nil {
				return err
			}
		}
	}
	return cleanGenerated(root, suffix, names)
}

// cleanRecordedFiles removes exact prior Atlas projections while preserving untracked native content.
func cleanRecordedFiles(opts WriteOptions) error {
	roots := []string{opts.Agent.SkillsPath(opts.Root)}
	if opts.Agent == agents.Copilot {
		roots = append(roots, agents.CopilotPromptsPath(opts.Root))
	}
	for _, recorded := range opts.PreviousFiles {
		path := recorded
		if !filepath.IsAbs(path) {
			path = filepath.Join(opts.Root, filepath.Clean(path))
		}
		if !withinAnyRoot(path, roots) {
			continue
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		_ = os.Remove(filepath.Dir(path))
	}
	return nil
}

// withinAnyRoot rejects recorded paths that escape the native skill directories.
func withinAnyRoot(path string, roots []string) bool {
	for _, root := range roots {
		relative, err := filepath.Rel(root, path)
		if err == nil && relative != "." && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// cleanGenerated removes only known Atlas projections before writing the current catalog.
func cleanGenerated(root string, suffix string, managedNames []string) error {
	managed := nameSet(managedNames)
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		path := filepath.Join(root, entry.Name())
		if entry.IsDir() {
			generatedPath := filepath.Join(path, "SKILL.md")
			if managed[entry.Name()] && fileExists(generatedPath) {
				if err := os.Remove(generatedPath); err != nil {
					return err
				}
				_ = os.Remove(path)
			}
			continue
		}
		if strings.HasSuffix(entry.Name(), suffix) && managed[strings.TrimSuffix(entry.Name(), suffix)] {
			if err := os.Remove(path); err != nil {
				return err
			}
		}
	}
	return nil
}

// cleanLegacyGeminiGenerated removes Atlas's obsolete GEMINI.md skill projections during migration.
func cleanLegacyGeminiGenerated(root string, managedNames []string) error {
	managed := nameSet(managedNames)
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		path := filepath.Join(root, entry.Name())
		generatedPath := filepath.Join(path, "GEMINI.md")
		if entry.IsDir() && managed[entry.Name()] && fileExists(generatedPath) {
			if err := os.Remove(generatedPath); err != nil {
				return err
			}
			_ = os.Remove(path)
		}
	}
	return nil
}

// promptNames returns Atlas-owned Copilot prompt names.
func promptNames() []string {
	names := make([]string, 0, len(Prompts()))
	for _, prompt := range Prompts() {
		names = append(names, prompt.Name)
	}
	return names
}

// nameSet supports exact ownership checks without treating every native skill as generated.
func nameSet(names []string) map[string]bool {
	set := map[string]bool{}
	for _, name := range names {
		set[name] = true
	}
	return set
}

// copyFile keeps user-owned skill sync simple and platform-neutral.
func copyFile(source string, target string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()

	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	out, err := os.Create(target)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// skillMarkdown renders a built-in skill in the common SKILL.md shape.
func skillMarkdown(skill Skill) string {
	return "---\nname: " + skill.Name + "\ndescription: " + skill.Description + "\n---\n\n# " + title(skill.Name) + "\n\n" + skill.Content
}

// copilotInstruction renders a built-in skill as a Copilot instruction file.
func copilotInstruction(skill Skill) string {
	return "---\napplyTo: \"**/*\"\n---\n\n# " + title(skill.Name) + "\n\n" + skill.Description + "\n\n" + skill.Content
}

// copilotPrompt renders a workflow prompt for Copilot.
func copilotPrompt(prompt Prompt) string {
	return "# " + title(prompt.Name) + "\n\n" + prompt.Description + "\n\n" + prompt.Content
}

// title converts stable skill ids into readable Markdown titles.
func title(name string) string {
	switch name {
	case "goforj-vue-starter-kit":
		return "GoForj Vue Starter Kit"
	case "goforj-react-starter-kit":
		return "GoForj React Starter Kit"
	case "goforj-templ-htmx-starter-kit":
		return "GoForj templ and htmx Starter Kit"
	case "goforj-shadcn-react":
		return "GoForj shadcn/ui for React"
	case "goforj-templ-components":
		return "GoForj templ Components"
	case "goforj-shadcn-vue":
		return "GoForj shadcn-vue"
	case "goforj-frontend-app-builder":
		return "GoForj Frontend App Builder"
	case "goforj-impeccable":
		return "GoForj Impeccable"
	case "goforj-ui-quality-gates":
		return "GoForj UI Quality Gates"
	case "goforj-orm":
		return "GoForj ORM"
	}
	parts := strings.Split(name, "-")
	for i, part := range parts {
		if part == "" {
			continue
		}
		parts[i] = strings.ToUpper(part[:1]) + part[1:]
	}
	return strings.Join(parts, " ")
}

// fileExists keeps user skill sync tolerant of optional SKILL.md files.
func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
