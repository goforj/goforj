package install

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"goforj.dev/internal/atlas"
	"goforj.dev/internal/atlas/agents"
	"goforj.dev/internal/atlas/config"
	atlasdocs "goforj.dev/internal/atlas/docs"
	"goforj.dev/internal/atlas/project"
)

func TestInstallerWritesAgentFilesAndConfig(t *testing.T) {
	root := writeGuidanceTestProject(t)
	installer := NewInstaller()

	result, err := installer.Install(context.Background(), Options{
		Root:      root,
		AllAgents: true,
		Project: project.Project{
			Root:          root,
			Name:          "demo",
			GoForjVersion: "0.18.0",
			Components:    []string{"web-api", "jobs"},
		},
	})
	if err != nil {
		t.Fatalf("install failed: %v", err)
	}
	if len(result.Agents) != 5 {
		t.Fatalf("expected 5 agents, got %d", len(result.Agents))
	}

	for _, path := range []string{"AGENTS.md", "CLAUDE.md", "GEMINI.md", filepath.Join(".github", "copilot-instructions.md")} {
		assertContains(t, filepath.Join(root, path), "<!-- goforj-atlas:start -->")
	}
	assertContains(t, filepath.Join(root, ".codex", "config.toml"), "atlas:mcp")
	assertContains(t, filepath.Join(root, ".mcp.json"), "goforj-atlas")
	assertContains(t, filepath.Join(root, ".vscode", "mcp.json"), "goforj-atlas")
	assertContains(t, filepath.Join(root, ".gemini", "settings.json"), "goforj-atlas")
	assertContains(t, filepath.Join(root, ".goforj", "atlas.json"), `"agents"`)
}

func TestInstallerPreservesUserGuidelineContent(t *testing.T) {
	root := writeGuidanceTestProject(t)
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("# Local Rules\n\nDo not delete me.\n"), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	_, err := NewInstaller().Install(context.Background(), Options{
		Root:   root,
		Agents: []string{"codex"},
		Project: project.Project{
			Root: root,
			Name: "demo",
		},
	})
	if err != nil {
		t.Fatalf("install failed: %v", err)
	}

	content := readFile(t, filepath.Join(root, "AGENTS.md"))
	if !strings.Contains(content, "# Local Rules\n\nDo not delete me.\n") || !strings.Contains(content, "<!-- goforj-atlas:start -->") {
		t.Fatalf("Atlas did not preserve user content and add its marker:\n%s", content)
	}
}

func TestInstallerDryRunReportsFilesWithoutWriting(t *testing.T) {
	root := writeGuidanceTestProject(t)
	result, err := NewInstaller().Install(context.Background(), Options{
		Root:   root,
		Agents: []string{"codex"},
		Project: project.Project{
			Root: root,
			Name: "demo",
		},
		DryRun: true,
	})
	if err != nil {
		t.Fatalf("dry run install failed: %v", err)
	}
	if len(result.Files) == 0 {
		t.Fatalf("expected planned files: %#v", result)
	}
	if _, err := os.Stat(filepath.Join(root, "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatalf("dry run wrote AGENTS.md: %v", err)
	}
	if _, err := os.Stat(config.FilePath(root)); !os.IsNotExist(err) {
		t.Fatalf("dry run wrote atlas config: %v", err)
	}
}

// TestUpdateMovesNativeGuidance checks that changing agents moves only the owned marker.
func TestUpdateMovesNativeGuidance(t *testing.T) {
	root := writeGuidanceTestProject(t)
	if _, err := NewInstaller().Install(t.Context(), Options{Root: root, Agents: []string{"codex"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := NewInstaller().Update(t.Context(), Options{Root: root, Agents: []string{"claude"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatalf("deselected guidance: %v", err)
	}
	assertContains(t, filepath.Join(root, "CLAUDE.md"), "<!-- goforj-atlas:start -->")
}

// TestStatusWarnsWhenLegacyGuidanceIsMissing preserves the direct installer health contract.
func TestStatusWarnsWhenLegacyGuidanceIsMissing(t *testing.T) {
	root := writeGuidanceTestProject(t)
	projectInfo := project.Project{Root: root, Name: "demo"}
	if _, err := NewInstaller().Install(context.Background(), Options{Root: root, Agents: []string{"codex"}, Project: projectInfo}); err != nil {
		t.Fatalf("install failed: %v", err)
	}
	if err := os.Remove(filepath.Join(root, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	for _, content := range []string{"", "Project instructions only", "<!-- goforj-atlas:start -->\n"} {
		if content != "" {
			if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		status, err := Status(t.Context(), StatusOptions{Root: root, Project: projectInfo})
		if err != nil {
			t.Fatalf("status failed: %v", err)
		}
		if len(status.Warnings) == 0 || status.Agents[0].GuidelinesPresent {
			t.Fatalf("guidance %q status = %#v", content, status)
		}
	}
}

func TestStatusReportsInstalledAndStaleSkills(t *testing.T) {
	root := writeGuidanceTestProject(t)
	_, err := NewInstaller(agents.Codex).Install(context.Background(), Options{
		Root:   root,
		Agents: []string{"codex"},
		Project: project.Project{
			Root:          root,
			Name:          "demo",
			GoForjVersion: "0.18.0",
		},
	})
	if err != nil {
		t.Fatalf("install failed: %v", err)
	}
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	cfg.Skills = []string{"old-skill"}
	if err := config.Save(root, cfg); err != nil {
		t.Fatalf("save config: %v", err)
	}

	status, err := Status(context.Background(), StatusOptions{
		Root:    root,
		Project: project.Project{Root: root, Name: "demo", GoForjVersion: "0.18.0"},
		Docs:    atlasdocs.StaticProvider{DocsMeta: atlasdocs.Manifest{Version: "0.18.0", Revision: "rev1"}},
		Agents:  []agents.Agent{agents.Codex},
	})
	if err != nil {
		t.Fatalf("status failed: %v", err)
	}
	if !status.Installed || status.Project != "demo" || status.GoForjVersion != "0.18.0" || status.DocsRevision != "rev1" {
		t.Fatalf("status = %#v", status)
	}
	if len(status.Agents) != 1 || !status.Agents[0].Configured || !status.Agents[0].MCPPresent || !status.Agents[0].GuidelinesPresent {
		t.Fatalf("agents = %#v", status.Agents)
	}
	if !status.Skills.Stale || len(status.Warnings) == 0 {
		t.Fatalf("expected stale skill warning: %#v", status)
	}
}

func TestUpdaterPreservesUserGuidelineContent(t *testing.T) {
	root := writeGuidanceTestProject(t)
	if _, err := NewInstaller(agents.Codex).Install(context.Background(), Options{
		Root:   root,
		Agents: []string{"codex"},
		Project: project.Project{
			Root: root,
			Name: "demo",
		},
	}); err != nil {
		t.Fatalf("install failed: %v", err)
	}
	path := filepath.Join(root, "AGENTS.md")
	content := "# Local Rules\n\nKeep this.\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write local content: %v", err)
	}
	if _, err := NewInstaller().Update(context.Background(), Options{
		Root:   root,
		Agents: []string{"codex"},
		Project: project.Project{
			Root: root,
			Name: "demo",
		},
	}); err != nil {
		t.Fatalf("update failed: %v", err)
	}
	if got := readFile(t, path); !strings.Contains(got, content) || !strings.Contains(got, "<!-- goforj-atlas:start -->") {
		t.Fatalf("Atlas did not preserve user content and add its marker:\n%s", got)
	}
}

func TestInstallerSelectsOnePreferredSystemAgent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, dir := range []string{".codex", ".claude"} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	root := writeGuidanceTestProject(t)
	result, err := NewInstaller(agents.Codex, agents.Claude).Install(context.Background(), Options{
		Root:    root,
		Project: project.Project{Root: root, Name: "demo"},
	})
	if err != nil {
		t.Fatalf("install failed: %v", err)
	}
	if len(result.Agents) != 1 || result.Agents[0] != "codex" {
		t.Fatalf("selected agents = %v, want [codex]", result.Agents)
	}
	if _, err := os.Stat(filepath.Join(root, "CLAUDE.md")); !os.IsNotExist(err) {
		t.Fatalf("unexpected Claude projection: %v", err)
	}
}

func TestUpdaterUsesCommittedAgentSelection(t *testing.T) {
	root := writeGuidanceTestProject(t)
	projectInfo := project.Project{Root: root, Name: "demo"}
	if _, err := NewInstaller().Install(context.Background(), Options{Root: root, Agents: []string{"codex"}, Project: projectInfo}); err != nil {
		t.Fatalf("install Codex: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "CLAUDE.md"), []byte("# User Claude Rules\n"), 0o644); err != nil {
		t.Fatalf("write Claude fixture: %v", err)
	}
	result, err := NewInstaller().Update(context.Background(), Options{Root: root, Project: projectInfo})
	if err != nil {
		t.Fatalf("update failed: %v", err)
	}
	if len(result.Agents) != 1 || result.Agents[0] != "codex" {
		t.Fatalf("updated agents = %v, want committed [codex]", result.Agents)
	}
	if got := readFile(t, filepath.Join(root, "CLAUDE.md")); got != "# User Claude Rules\n" {
		t.Fatalf("unconfigured Claude file changed: %q", got)
	}
}

func TestUpdaterRefreshesOneSurfaceWithoutDisablingOthers(t *testing.T) {
	root := writeGuidanceTestProject(t)
	projectInfo := project.Project{Root: root, Name: "demo"}
	if _, err := NewInstaller().Install(context.Background(), Options{Root: root, Agents: []string{"codex"}, Project: projectInfo}); err != nil {
		t.Fatalf("install Codex: %v", err)
	}
	if _, err := NewInstaller().Update(context.Background(), Options{Root: root, Guidelines: new(true), Project: projectInfo}); err != nil {
		t.Fatalf("update guidelines: %v", err)
	}
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if !cfg.Features.Guidelines || !cfg.Features.Skills || !cfg.Features.MCP {
		t.Fatalf("focused update disabled configured surfaces: %#v", cfg.Features)
	}
	for _, path := range []string{filepath.Join(root, ".agents", "skills"), filepath.Join(root, ".codex", "config.toml")} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("configured surface disappeared at %s: %v", path, err)
		}
	}
}

func TestUpdateAppliesExplicitSurfaceDisable(t *testing.T) {
	root := writeGuidanceTestProject(t)
	projectInfo := project.Project{Root: root, Name: "demo"}
	if _, err := NewInstaller().Install(context.Background(), Options{Root: root, Agents: []string{"codex"}, Project: projectInfo}); err != nil {
		t.Fatalf("install Codex: %v", err)
	}
	disabled := false
	_, err := NewInstaller().Update(context.Background(), Options{
		Root:       root,
		Project:    projectInfo,
		Guidelines: &disabled,
	})
	if err != nil {
		t.Fatalf("disable guidelines: %v", err)
	}
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.Features.Guidelines || !cfg.Features.Skills || !cfg.Features.MCP {
		t.Fatalf("features = %#v", cfg.Features)
	}
	if _, err := os.Stat(filepath.Join(root, "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatalf("disabled guidance: %v", err)
	}
}

func TestUpdaterDiscoverReplacesCommittedAgentSelection(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := writeGuidanceTestProject(t)
	projectInfo := project.Project{Root: root, Name: "demo"}
	if _, err := NewInstaller().Install(context.Background(), Options{Root: root, Agents: []string{"codex"}, Project: projectInfo}); err != nil {
		t.Fatalf("install Codex: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
		t.Fatalf("mkdir Claude home: %v", err)
	}
	result, err := NewInstaller().Update(context.Background(), Options{Root: root, Discover: true, Project: projectInfo})
	if err != nil {
		t.Fatalf("discover update: %v", err)
	}
	if len(result.Agents) != 1 || result.Agents[0] != "claude" {
		t.Fatalf("discovered agents = %v, want [claude]", result.Agents)
	}
}

func TestInstallerPrunesDeselectedAgentProjections(t *testing.T) {
	root := writeGuidanceTestProject(t)
	projectInfo := project.Project{Root: root, Name: "demo"}
	if _, err := NewInstaller().Install(context.Background(), Options{Root: root, AllAgents: true, Project: projectInfo}); err != nil {
		t.Fatalf("install all agents: %v", err)
	}
	claudePath := filepath.Join(root, "CLAUDE.md")
	if err := os.WriteFile(claudePath, []byte("# User Rules\n\nKeep me.\n"), 0o644); err != nil {
		t.Fatalf("append Claude rules: %v", err)
	}
	if _, err := NewInstaller().Install(context.Background(), Options{Root: root, Agents: []string{"codex"}, Project: projectInfo}); err != nil {
		t.Fatalf("reinstall Codex: %v", err)
	}
	claude := readFile(t, claudePath)
	if claude != "# User Rules\n\nKeep me.\n" {
		t.Fatalf("Claude user content was not preserved cleanly:\n%s", claude)
	}
	for _, path := range []string{filepath.Join(root, ".claude"), filepath.Join(root, ".gemini"), filepath.Join(root, ".vscode"), filepath.Join(root, "GEMINI.md"), filepath.Join(root, ".mcp.json")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("deselected projection remains at %s: %v", path, err)
		}
	}
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.Version != config.CurrentVersion || len(cfg.Agents) != 1 || cfg.Agents[0] != "codex" {
		t.Fatalf("unexpected config after pruning: %#v", cfg)
	}
}

func TestInstallerPrunesDisabledSurfaces(t *testing.T) {
	root := writeGuidanceTestProject(t)
	projectInfo := project.Project{Root: root, Name: "demo"}
	if _, err := NewInstaller().Install(context.Background(), Options{Root: root, Agents: []string{"codex"}, Project: projectInfo}); err != nil {
		t.Fatalf("install Codex: %v", err)
	}
	if _, err := NewInstaller().Install(context.Background(), Options{Root: root, Agents: []string{"codex"}, Guidelines: new(true), Project: projectInfo}); err != nil {
		t.Fatalf("reinstall guidelines only: %v", err)
	}
	for _, path := range []string{filepath.Join(root, ".agents"), filepath.Join(root, ".codex")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("disabled surface remains at %s: %v", path, err)
		}
	}
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if !cfg.Features.Guidelines || cfg.Features.Skills || cfg.Features.MCP {
		t.Fatalf("unexpected configured surfaces: %#v", cfg.Features)
	}
	if len(cfg.GeneratedFiles["codex"]) != 0 {
		t.Fatalf("unexpected generated-file ownership: %#v", cfg.GeneratedFiles)
	}
	status, err := Status(context.Background(), StatusOptions{Root: root, Project: projectInfo})
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if len(status.Warnings) != 0 || status.Skills.Expected != 0 || status.Skills.Stale {
		t.Fatalf("doctor warned about intentionally disabled surfaces: %#v", status)
	}
}

func TestStatusChecksSkillsForEveryConfiguredAgent(t *testing.T) {
	root := writeGuidanceTestProject(t)
	projectInfo := project.Project{Root: root, Name: "demo"}
	if _, err := NewInstaller().Install(context.Background(), Options{Root: root, Agents: []string{"codex", "claude"}, Project: projectInfo}); err != nil {
		t.Fatalf("install agents: %v", err)
	}
	missing := filepath.Join(root, ".claude", "skills", "goforj-make-commands", "SKILL.md")
	if err := os.Remove(missing); err != nil {
		t.Fatalf("remove fixture skill: %v", err)
	}
	status, err := Status(context.Background(), StatusOptions{Root: root, Project: projectInfo})
	if err != nil {
		t.Fatalf("status failed: %v", err)
	}
	if !status.Skills.Stale || !slices.Contains(status.Skills.Missing, "claude/goforj-make-commands") {
		t.Fatalf("status did not report second-agent skill gap: %#v", status.Skills)
	}
}

// assertContains checks for expected content in a generated integration file.
func assertContains(t *testing.T, path string, want string) {
	t.Helper()
	content := readFile(t, path)
	if !strings.Contains(content, want) {
		t.Fatalf("%s did not contain %q:\n%s", path, want, content)
	}
}

// readFile reads fixture output and attributes read failures to the calling test.
func readFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(content)
}

// TestInstallPreflightsAllLaunchers validates later agents before installing anything for earlier ones.
func TestInstallPreflightsAllLaunchers(t *testing.T) {
	root := writeGuidanceTestProject(t)
	path := filepath.Join(root, ".mcp.json")
	if err := os.WriteFile(path, []byte("null"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, dry := range []bool{true, false} {
		_, err := NewInstaller().Install(t.Context(), Options{Root: root, AllAgents: true, DryRun: dry})
		if err == nil || !strings.Contains(err.Error(), ".mcp.json") {
			t.Fatalf("invalid launcher: %v", err)
		}
		entries, err := os.ReadDir(root)
		if err != nil || len(entries) != 2 {
			t.Fatalf("partial install: %v %v", entries, err)
		}
	}
}

// TestDeselectionPreservesDisabledSurfaces checks files the user installed independently of Atlas.
func TestDeselectionPreservesDisabledSurfaces(t *testing.T) {
	root := writeGuidanceTestProject(t)
	if _, err := NewInstaller().Install(t.Context(), Options{Root: root, Agents: []string{"claude"}, Guidelines: new(true)}); err != nil {
		t.Fatal(err)
	}
	skill := filepath.Join(root, ".claude", "skills", "goforj-app-architecture", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(skill), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(skill, []byte("# Custom skill"), 0o644); err != nil {
		t.Fatal(err)
	}
	launcher := filepath.Join(root, ".mcp.json")
	if err := os.WriteFile(launcher, []byte("user-managed"), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := NewInstaller().Update(t.Context(), Options{Root: root, Agents: []string{"codex", "codex"}})
	if err != nil || !slices.Equal(result.Agents, []string{"codex"}) {
		t.Fatalf("selection: %v %v", result.Agents, err)
	}
	if readFile(t, skill) != "# Custom skill" || readFile(t, launcher) != "user-managed" {
		t.Fatal("removed unowned Claude configuration")
	}
}

// TestSwitchToNewAgentWithDisabledSurfacesLeavesExistingFiles protects a native client that Atlas has never managed.
func TestSwitchToNewAgentWithDisabledSurfacesLeavesExistingFiles(t *testing.T) {
	root := writeGuidanceTestProject(t)
	if _, err := NewInstaller().Install(t.Context(), Options{Root: root, Agents: []string{"codex"}}); err != nil {
		t.Fatal(err)
	}
	skill := filepath.Join(root, ".claude", "skills", "goforj-app-architecture", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(skill), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{skill, filepath.Join(root, ".mcp.json")} {
		if err := os.WriteFile(path, []byte("hand-maintained"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := NewInstaller().Update(t.Context(), Options{Root: root, Agents: []string{"claude"}, Skills: new(false), MCP: new(false)}); err != nil {
		t.Fatal(err)
	}
	if readFile(t, skill) != "hand-maintained" || readFile(t, filepath.Join(root, ".mcp.json")) != "hand-maintained" {
		t.Fatal("modified a previously unmanaged agent")
	}
}

// TestCloneRestoresCodexLauncher checks the files a new contributor can use before MCP starts.
func TestCloneRestoresCodexLauncher(t *testing.T) {
	root := writeGuidanceTestProject(t)
	installer := NewInstaller()
	if _, err := installer.Install(t.Context(), Options{Root: root, Agents: []string{"codex"}}); err != nil {
		t.Fatal(err)
	}
	launcher := filepath.Join(root, ".codex", "config.toml")
	if err := os.Remove(launcher); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"forj atlas:doctor", "forj atlas:update", "s.CreateTable", "s.DropTable", "Reserve `s.SQL`", "forj migrate --dry-run", "forj make:model posts --package posts", "NewService(db orm.DB)", "cmd.Arg(&c.Title)", "cmd.Flag(&c.DryRun)", "Run(ctx context.Context)", "forj posts:add --help", "forj build"} {
		assertContains(t, filepath.Join(root, "AGENTS.md"), want)
	}
	for _, v := range []string{"v0.55.0", "v0.56.0"} {
		if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/blog\nrequire goforj.dev "+v+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := installer.Update(t.Context(), Options{Root: root}); err != nil {
			t.Fatal(err)
		}
		assertContains(t, filepath.Join(root, "AGENTS.md"), v)
		assertContains(t, launcher, "atlas:mcp")
	}
}

// TestSharedOpenCodeFiles checks switching owners and keeping unrelated OpenCode settings.
func TestSharedOpenCodeFiles(t *testing.T) {
	root := writeGuidanceTestProject(t)
	launcher := filepath.Join(root, "opencode.json")
	writeFile(t, launcher, `{"theme":"system","mcp":{"other":{"enabled":false}}}`)
	skill := filepath.Join(root, ".agents", "skills", "goforj-make-commands", "SKILL.md")
	installer := NewInstaller()
	var expected int
	for _, names := range [][]string{{"opencode"}, {"codex", "opencode"}, {"opencode"}, {"codex"}, {"opencode", "codex"}, {"codex"}} {
		result, err := installer.Install(t.Context(), Options{Root: root, Agents: names})
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, path := range result.Files {
			if path == skill {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("skill written %d times for %v", count, names)
		}
		if strings.Count(readFile(t, filepath.Join(root, "AGENTS.md")), "<!-- goforj-atlas:start -->") != 1 {
			t.Fatal("incorrect shared guidance")
		}
		assertContains(t, skill, "forj")
		status, err := Status(t.Context(), StatusOptions{Root: root, Project: atlas.Project(root)})
		if err != nil {
			t.Fatal(err)
		}
		if expected == 0 {
			expected = status.Skills.Expected
		}
		if expected == 0 || status.Skills.Expected != expected || status.Skills.Present != expected {
			t.Fatalf("skills for %v: %+v", names, status.Skills)
		}
		enabled, err := agents.ProjectMCPConfigured(agents.OpenCode, root)
		if err != nil || enabled != slices.Contains(names, "opencode") {
			t.Fatalf("OpenCode MCP for %v: %t %v", names, enabled, err)
		}
		assertContains(t, launcher, `"other"`)
		assertContains(t, launcher, `"theme": "system"`)
	}
}

// TestUpdateInstallsORMGuide keeps migration guidance current even in Projects rendered before the switch.
func TestUpdateInstallsORMGuide(t *testing.T) {
	root := writeGuidanceTestProject(t)
	source := filepath.Join(root, ".ai", "skills", "upgrading-goforj", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(source), 0755); err != nil {
		t.Fatal(err)
	}
	const custom = "# Local upgrade procedure\n"
	if err := os.WriteFile(source, []byte(custom), 0644); err != nil {
		t.Fatal(err)
	}
	opts := Options{Root: root, Agents: []string{"codex", "copilot"}, Project: project.Project{Root: root, Name: "demo", Components: []string{"database_sqlite"}}}
	for range 2 {
		if _, err := NewInstaller().Update(t.Context(), opts); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{".agents/skills/goforj-orm/SKILL.md", ".github/instructions/goforj-orm.instructions.md"} {
			for _, want := range []string{
				"# GoForj ORM",
				"db.Query[Post]()",
				"forj make:model posts --package blog",
				"queries_gen.go",
				"func(tx orm.DB) error",
				"innermost callback session",
				"orm.ErrTxBusy",
				"func (p Post) Fields(f orm.Fields)",
				"f.Field(p.Labels).JSON()",
				"f.Field(p.Body).Compress(compressor).Encrypt(cipher)",
				"Typed patches apply field rules but skip record hooks",
				"orm.Constraint.Value",
				`Code("a")`,
			} {
				assertContains(t, filepath.Join(root, path), want)
			}
		}
		for _, path := range []string{source, filepath.Join(root, ".agents/skills/upgrading-goforj/SKILL.md")} {
			if readFile(t, path) != custom {
				t.Fatalf("overwrote Project guidance at %s", path)
			}
		}
	}
}

// TestSkillsOnlyRefreshRetiresRepositoryAdvice checks both the durable source and its agent copy.
func TestSkillsOnlyRefreshRetiresRepositoryAdvice(t *testing.T) {
	root := writeGuidanceTestProject(t)
	source := filepath.Join(root, ".ai/skills/upgrading-goforj/SKILL.md")
	if err := os.MkdirAll(filepath.Dir(source), 0755); err != nil {
		t.Fatal(err)
	}
	previous := "# App instructions\r\n\r\n" + strings.ReplaceAll(legacyRepositoryAdvice, "\n", "\r\n") + "\r\n\r\nKeep this procedure.\r\n"
	if err := os.WriteFile(source, []byte(previous), 0644); err != nil {
		t.Fatal(err)
	}
	enabled := true
	opts := Options{Root: root, Agents: []string{"codex"}, Skills: &enabled, DryRun: true, Project: project.Project{Root: root, Name: "demo", Components: []string{"cli"}}}
	result, err := NewInstaller().Update(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(result.Files, source) || readFile(t, source) != previous {
		t.Fatal("preview must report the source without changing it")
	}
	opts.DryRun = false
	for range 2 {
		if _, err := NewInstaller().Update(t.Context(), opts); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{source, filepath.Join(root, ".agents/skills/upgrading-goforj/SKILL.md")} {
			got := readFile(t, path)
			if strings.Contains(got, "GORM") || !strings.Contains(got, "docs/upgrades/orm.md") || !strings.HasPrefix(got, "# App instructions\r\n") || !strings.HasSuffix(got, "Keep this procedure.\r\n") {
				t.Fatalf("unexpected guidance: %s", got)
			}
		}
		assertContains(t, filepath.Join(root, ".agents/skills/goforj-orm/SKILL.md"), "db.Query[Post]()")
	}
}
