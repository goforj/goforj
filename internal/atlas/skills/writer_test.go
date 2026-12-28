package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"goforj.dev/internal/atlas/agents"
	"goforj.dev/internal/atlas/project"
)

// reviewAssets are the two supporting files added to the catalog by the browser workflow.
var reviewAssets = []string{
	"goforj-ui-quality-gates/review.mjs",
	"goforj-ui-quality-gates/tools-lock.json",
}

func TestWriteSkillMDFiles(t *testing.T) {
	root := t.TempDir()
	paths, err := Write(WriteOptions{Root: root, Agent: agents.Codex})
	if err != nil {
		t.Fatalf("write skills: %v", err)
	}
	if len(paths) != len(Catalog())+len(reviewAssets) {
		t.Fatalf("expected %d paths, got %d", len(Catalog())+len(reviewAssets), len(paths))
	}
	assertFile(t, filepath.Join(root, ".agents", "skills", "goforj-make-commands", "SKILL.md"))
	content, err := os.ReadFile(filepath.Join(root, ".agents", "skills", "goforj-make-commands", "SKILL.md"))
	if err != nil {
		t.Fatalf("read generated skill: %v", err)
	}
	assertHasPrefix(t, string(content), "---")
	assertContainsInText(t, string(content), "name: goforj-make-commands")
	assertContainsInText(t, string(content), "description: Prefer GoForj make commands for framework scaffolding.")
}

func TestWriteCopilotInstructionsAndPrompts(t *testing.T) {
	root := t.TempDir()
	paths, err := Write(WriteOptions{Root: root, Agent: agents.Copilot, IncludePrompts: true})
	if err != nil {
		t.Fatalf("write skills: %v", err)
	}
	if len(paths) != len(Catalog())+len(reviewAssets)+len(Prompts()) {
		t.Fatalf("unexpected path count %d", len(paths))
	}
	assertFile(t, filepath.Join(root, ".github", "instructions", "goforj-app-architecture.instructions.md"))
	assertFile(t, filepath.Join(root, ".github", "prompts", "goforj-add-route.prompt.md"))
}

func TestWriteGeminiContextFiles(t *testing.T) {
	root := t.TempDir()
	paths, err := Write(WriteOptions{Root: root, Agent: agents.Gemini})
	if err != nil {
		t.Fatalf("write skills: %v", err)
	}
	if len(paths) != len(Catalog())+len(reviewAssets) {
		t.Fatalf("expected %d paths, got %d", len(Catalog())+len(reviewAssets), len(paths))
	}
	assertFile(t, filepath.Join(root, ".gemini", "skills", "goforj-app-architecture", "SKILL.md"))
}

func TestWritePreservesNativeSkillsNotOwnedByAtlas(t *testing.T) {
	root := t.TempDir()
	nativeSkill := filepath.Join(root, ".agents", "skills", "manual-skill", "SKILL.md")
	writeSkillTestFile(t, nativeSkill, "# Manual Skill\n")

	if _, err := Write(WriteOptions{Root: root, Agent: agents.Codex}); err != nil {
		t.Fatalf("write skills: %v", err)
	}

	content, err := os.ReadFile(nativeSkill)
	if err != nil {
		t.Fatalf("read manual skill: %v", err)
	}
	if string(content) != "# Manual Skill\n" {
		t.Fatalf("manual skill changed: %q", content)
	}
}

func TestWritePreservesExtraFilesInsideAtlasSkillDirectory(t *testing.T) {
	root := t.TempDir()
	extra := filepath.Join(root, ".agents", "skills", "goforj-app-architecture", "notes.md")
	writeSkillTestFile(t, extra, "# Local Notes\n")
	writeSkillTestFile(t, filepath.Join(filepath.Dir(extra), "SKILL.md"), "# Old Atlas Skill\n")

	if _, err := Write(WriteOptions{Root: root, Agent: agents.Codex, PreviousSkills: []string{"goforj-app-architecture"}}); err != nil {
		t.Fatalf("write skills: %v", err)
	}

	content, err := os.ReadFile(extra)
	if err != nil {
		t.Fatalf("read local notes: %v", err)
	}
	if string(content) != "# Local Notes\n" {
		t.Fatalf("local notes changed: %q", content)
	}
}

func TestWriteRemovesRecordedProjectSkillAfterSourceIsDeleted(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, ".ai", "skills", "local-skill", "SKILL.md")
	writeSkillTestFile(t, source, "# Local Skill\n")
	first, err := Write(WriteOptions{Root: root, Agent: agents.Codex})
	if err != nil {
		t.Fatalf("initial write: %v", err)
	}
	if err := os.Remove(source); err != nil {
		t.Fatalf("remove source fixture: %v", err)
	}
	if _, err := Write(WriteOptions{Root: root, Agent: agents.Codex, PreviousFiles: first}); err != nil {
		t.Fatalf("update write: %v", err)
	}
	projection := filepath.Join(root, ".agents", "skills", "local-skill", "SKILL.md")
	if _, err := os.Stat(projection); !os.IsNotExist(err) {
		t.Fatalf("stale project skill projection remains: %v", err)
	}
}

func TestWriteRejectsRecordedPathsOutsideNativeSkillRoots(t *testing.T) {
	root := t.TempDir()
	victim := filepath.Join(root, "keep.txt")
	writeSkillTestFile(t, victim, "keep\n")
	if _, err := Write(WriteOptions{Root: root, Agent: agents.Codex, PreviousFiles: []string{"keep.txt", "../outside.txt"}}); err != nil {
		t.Fatalf("write skills: %v", err)
	}
	content, err := os.ReadFile(victim)
	if err != nil || string(content) != "keep\n" {
		t.Fatalf("non-skill path changed: %q, %v", content, err)
	}
}

func TestWriteGeminiRemovesLegacyAtlasContextFiles(t *testing.T) {
	root := t.TempDir()
	legacy := filepath.Join(root, ".gemini", "skills", "goforj-app-architecture", "GEMINI.md")
	writeSkillTestFile(t, legacy, "# Legacy Atlas Skill\n")
	if _, err := Write(WriteOptions{Root: root, Agent: agents.Gemini, PreviousSkills: []string{"goforj-app-architecture"}}); err != nil {
		t.Fatalf("write skills: %v", err)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("legacy Gemini projection remains: %v", err)
	}
	assertFile(t, filepath.Join(root, ".gemini", "skills", "goforj-app-architecture", "SKILL.md"))
}

func TestProjectSkillsListsDirectoriesAndMarkdownFiles(t *testing.T) {
	root := t.TempDir()
	writeSkillTestFile(t, filepath.Join(root, ".ai", "skills", "local-skill", "SKILL.md"), "# Local Skill\n")
	writeSkillTestFile(t, filepath.Join(root, ".ai", "skills", "runbook.md"), "# Runbook\n")
	writeSkillTestFile(t, filepath.Join(root, ".ai", "skills", "draft", "notes.md"), "# Ignored\n")

	projectSkills, err := ProjectSkills(root)
	if err != nil {
		t.Fatalf("project skills: %v", err)
	}
	if len(projectSkills) != 2 {
		t.Fatalf("expected 2 project skills, got %#v", projectSkills)
	}
	if projectSkills[0].Name != "local-skill" || projectSkills[1].Name != "runbook" {
		t.Fatalf("unexpected project skills %#v", projectSkills)
	}
}

func TestScaffoldProjectSkill(t *testing.T) {
	root := t.TempDir()
	path, err := ScaffoldProjectSkill(root, "checkout-rules")
	if err != nil {
		t.Fatalf("scaffold project skill: %v", err)
	}
	assertFile(t, path)
	if _, err := ScaffoldProjectSkill(root, "checkout-rules"); err == nil {
		t.Fatal("expected duplicate skill error")
	}
	if _, err := ScaffoldProjectSkill(root, "CheckoutRules"); err == nil {
		t.Fatal("expected invalid skill name error")
	}
}

// assertContainsInText checks the wording emitted for an agent.
func assertContainsInText(t *testing.T, got string, want string) {
	t.Helper()
	if !strings.Contains(got, want) {
		t.Fatalf("missing text %q in %q", want, got)
	}
}

// assertHasPrefix checks the required opening of a generated skill file.
func assertHasPrefix(t *testing.T, got string, want string) {
	t.Helper()
	if !strings.HasPrefix(got, want) {
		t.Fatalf("expected prefix %q in %q", want, got)
	}
}

// assertFile checks that the expected skill file was created.
func assertFile(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected file %s: %v", path, err)
	}
}

// writeSkillTestFile creates a Project skill fixture under the test root.
func writeSkillTestFile(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// TestSkillPreviewMatchesInstalledFiles checks the preview and native copies of built-in and Project-owned skills.
func TestSkillPreviewMatchesInstalledFiles(t *testing.T) {
	paths := map[agents.Agent]string{
		agents.Codex:    ".agents/skills/%s/SKILL.md",
		agents.OpenCode: ".agents/skills/%s/SKILL.md",
		agents.Claude:   ".claude/skills/%s/SKILL.md",
		agents.Copilot:  ".github/instructions/%s.instructions.md",
		agents.Gemini:   ".gemini/skills/%s/SKILL.md",
	}
	for _, agent := range agents.Builtins() {
		t.Run(agent.Name(), func(t *testing.T) {
			pattern, ok := paths[agent]
			if !ok {
				t.Fatal("missing expected native path for this agent")
			}
			root := t.TempDir()
			for _, name := range []string{"on-call.md", "billing/SKILL.md", "billing/examples/tax.txt"} {
				writeSkillTestFile(t, filepath.Join(root, ".ai", "skills", name), name)
			}
			opts := WriteOptions{Root: root, Agent: agent, IncludePrompts: true, DryRun: true}
			plan, err := Write(opts)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(agent.SkillsPath(root)); !os.IsNotExist(err) {
				t.Fatal("preview wrote native skills")
			}
			opts.DryRun = false
			actual, err := Write(opts)
			if err != nil || !slices.Equal(plan, actual) {
				t.Fatalf("preview differs from live: %v", err)
			}
			notification := filepath.Join(root, fmt.Sprintf(pattern, "goforj-notification-delivery"))
			body, err := os.ReadFile(notification)
			if err != nil || !strings.Contains(string(body), "ErrOutcomeUnknown") {
				t.Fatalf("missing notification delivery policy in %s: %v", notification, err)
			}

			projectFile := fmt.Sprintf(pattern, "billing")
			expected := map[string]string{projectFile: "billing/SKILL.md"}
			if agent != agents.Copilot {
				expected[filepath.Join(filepath.Dir(projectFile), "examples/tax.txt")] = "billing/examples/tax.txt"
			}
			for file, want := range expected {
				path := filepath.Join(root, file)
				if !slices.Contains(plan, path) {
					t.Errorf("preview omitted %s", file)
				}
				body, err := os.ReadFile(path)
				if err != nil || string(body) != want {
					t.Errorf("%s: got %q, %v, want %q", file, body, err, want)
				}
			}
		})
	}
}

// TestFrontendDesignWorkflows verifies a fresh client can resolve each playbook without a global installation.
func TestFrontendDesignWorkflows(t *testing.T) {
	for _, tc := range []struct{ kit, component string }{
		{"vue", "shadcn-vue"},
		{"react", "shadcn-react"},
		{"templ_htmx", "templ-components"},
	} {
		for _, a := range agents.Builtins() {
			t.Run(tc.kit+"/"+a.Name(), func(t *testing.T) {
				opts := WriteOptions{Root: t.TempDir(), Agent: a, Project: project.Project{Name: "example", FrontendKit: tc.kit},
					DryRun: true,
				}
				preview, err := Write(opts)
				if err != nil {
					t.Fatal(err)
				}
				opts.DryRun = false
				paths, err := Write(opts)
				if err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(preview, paths) {
					t.Fatal("preview and install disagree")
				}
				root := a.SkillsPath(opts.Root)
				_, guidance := StarterKitGuidance(tc.kit)
				for _, name := range []string{"frontend-app-builder", "impeccable", tc.component, "ui-quality-gates"} {
					id := "goforj-" + name
					if !strings.Contains(guidance, id) {
						t.Errorf("missing workflow step %s", id)
					}
					path := filepath.Join(root, id, "SKILL.md")
					if a == agents.Copilot {
						path = filepath.Join(root, id+".instructions.md")
					}
					assertFile(t, path)
				}
				for _, ref := range reviewAssets {
					target := filepath.Join(root, ref)
					assertFile(t, target)
					if !slices.Contains(paths, target) {
						t.Errorf("missing ownership record for %s", ref)
					}
				}
				opts.PreviousFiles = paths
				opts.Project.FrontendKit = ""
				if _, err := Write(opts); err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(filepath.Join(root, "goforj-ui-quality-gates", "review.mjs")); !os.IsNotExist(err) {
					t.Fatalf("stale browser runner after kit switch: %v", err)
				}
			})
		}
	}
}
