package install

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"goforj.dev/internal/atlas/agents"
	"goforj.dev/internal/atlas/config"
	"goforj.dev/internal/atlas/guidelines"
	"goforj.dev/project"
)

// TestReconcileAgentGuidanceUsesStableCodexFallback proves baseline guidance does not depend on host detection or Atlas installation.
func TestReconcileAgentGuidanceUsesStableCodexFallback(t *testing.T) {
	root := writeGuidanceTestProject(t)
	result, err := ReconcileAgentGuidance(root, project.AgentGuidanceBaseline)
	if err != nil {
		t.Fatalf("ReconcileAgentGuidance(): %v", err)
	}
	content := readGuidanceTestFile(t, filepath.Join(root, "AGENTS.md"))
	if !strings.Contains(content, "`forj make:*`") || !strings.Contains(content, "flat, self-contained, and portable") || !strings.Contains(content, "can stand on its own") || !strings.Contains(content, "<!-- "+guidelines.Marker+":start -->") {
		t.Fatalf("AGENTS.md missing canonical baseline:\n%s", content)
	}
	for _, want := range []string{"s.CreateTable", "forj make:model posts --package posts", "NewService(db orm.DB)", "docs/upgrades/orm.md", "cmd.Arg(&c.Title)", "when MCP is unavailable", "fresh local keys"} {
		if !strings.Contains(content, want) {
			t.Errorf("guidelines-only install missing %q", want)
		}
	}
	if len(result.Updated) != 4 || !slices.Contains(result.Updated, filepath.Join(root, "AGENTS.md")) {
		t.Fatalf("result = %#v", result)
	}
	if _, err := os.Stat(config.FilePath(root)); !os.IsNotExist(err) {
		t.Fatalf("baseline reconciliation created Atlas installation state: %v", err)
	}
}

// TestReconcileAgentGuidanceSupportsEveryNativeTarget prevents baseline ownership from becoming Codex-specific.
func TestReconcileAgentGuidanceSupportsEveryNativeTarget(t *testing.T) {
	root := writeGuidanceTestProject(t)
	names := []string{}
	for _, agent := range agents.Builtins() {
		names = append(names, agent.Name())
	}
	if err := config.Save(root, config.Config{
		Version:  config.CurrentVersion,
		Features: config.Features{Guidelines: true},
		Agents:   names,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := ReconcileAgentGuidance(root, project.AgentGuidanceBaseline); err != nil {
		t.Fatal(err)
	}
	for _, agent := range agents.Builtins() {
		content := readGuidanceTestFile(t, agent.GuidelinesPath(root))
		if !strings.Contains(content, "<!-- "+guidelines.Marker+":start -->") {
			t.Fatalf("%s projection missing managed marker", agent.Name())
		}
	}
}

// TestReconcileAgentGuidancePreservesUserContentAndRemovesOnlyManagedBlocks protects native instruction ownership.
func TestReconcileAgentGuidancePreservesUserContentAndRemovesOnlyManagedBlocks(t *testing.T) {
	root := writeGuidanceTestProject(t)
	path := filepath.Join(root, "AGENTS.md")
	if err := os.WriteFile(path, []byte("# Local Rules\n\nKeep this.\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := ReconcileAgentGuidance(root, project.AgentGuidanceBaseline); err != nil {
		t.Fatal(err)
	}
	if _, err := ReconcileAgentGuidance(root, project.AgentGuidanceNone); err != nil {
		t.Fatal(err)
	}
	content := readGuidanceTestFile(t, path)
	if content != "# Local Rules\n\nKeep this.\n" {
		t.Fatalf("user guidance changed:\n%s", content)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Fatalf("mode = %o, want 640", info.Mode().Perm())
	}
}

// TestReconcileAgentGuidanceUsesCommittedTargets prevents render behavior from changing with the developer machine.
func TestReconcileAgentGuidanceUsesCommittedTargets(t *testing.T) {
	root := writeGuidanceTestProject(t)
	if err := config.Save(root, config.Config{
		Version:  config.CurrentVersion,
		Features: config.Features{Guidelines: true},
		Agents:   []string{"claude"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte(guidelines.Block("stale")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReconcileAgentGuidance(root, project.AgentGuidanceBaseline); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatalf("unselected Codex projection remains: %v", err)
	}
	content := readGuidanceTestFile(t, filepath.Join(root, "CLAUDE.md"))
	if !strings.Contains(content, "`forj make:*`") {
		t.Fatalf("CLAUDE.md missing baseline:\n%s", content)
	}
}

// TestApplyGuidanceUsesEveryTarget checks each selected agent's native file.
func TestApplyGuidanceUsesEveryTarget(t *testing.T) {
	root := writeGuidanceTestProject(t)
	targets := []string{}
	for _, agent := range agents.Builtins() {
		targets = append(targets, agent.Name())
	}
	cfg, err := loadGuidanceConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := applyGuidance(root, cfg, project.AgentGuidanceBaseline, targets, false, false); err != nil {
		t.Fatalf("ApplyGuidance(): %v", err)
	}
	for _, agent := range agents.Builtins() {
		content := readGuidanceTestFile(t, agent.GuidelinesPath(root))
		if !strings.Contains(content, "<!-- "+guidelines.Marker+":start -->") {
			t.Fatalf("%s projection missing managed marker", agent.Name())
		}
	}
}

// TestApplyGuidanceRejectsTargetsBeforeMutation keeps configuration and native projections on one failure boundary.
func TestApplyGuidanceRejectsTargetsBeforeMutation(t *testing.T) {
	root := writeGuidanceTestProject(t)
	configurationPath := filepath.Join(root, ".goforj.yml")
	before, err := os.ReadFile(configurationPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := loadGuidanceConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	_, err = applyGuidance(root, cfg, project.AgentGuidanceNone, []string{"unsupported"}, false, false)
	if err == nil || !strings.Contains(err.Error(), `unsupported agent "unsupported"`) {
		t.Fatalf("ApplyGuidance() error = %v, want unsupported target", err)
	}
	after, err := os.ReadFile(configurationPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, before) {
		t.Fatalf("configuration changed after rejected target:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	for _, agent := range agents.Builtins() {
		if _, err := os.Stat(agent.GuidelinesPath(root)); !os.IsNotExist(err) {
			t.Fatalf("rejected target changed %s projection: %v", agent.Name(), err)
		}
	}
}

// TestInferAgentGuidanceUsesOnlyManagedLegacyEvidence avoids claiming user-authored instructions as GoForj-owned.
func TestInferAgentGuidanceUsesOnlyManagedLegacyEvidence(t *testing.T) {
	root := writeGuidanceTestProject(t)
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("The marker is <!-- goforj-atlas:start -->.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	guidance, err := InferAgentGuidance(root)
	if err != nil {
		t.Fatal(err)
	}
	if guidance != project.AgentGuidanceNone {
		t.Fatalf("user-authored guidance inferred as %q", guidance)
	}
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("<!-- goforj-atlas:start -->\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := InferAgentGuidance(root); err == nil {
		t.Fatal("accepted incomplete legacy guidance")
	}
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte(guidelines.Block("legacy")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	guidance, err = InferAgentGuidance(root)
	if err != nil {
		t.Fatal(err)
	}
	if guidance != project.AgentGuidanceBaseline {
		t.Fatalf("managed guidance inferred as %q", guidance)
	}
}

// TestRunInstallSynchronizesDurableGuidance proves optional Atlas installation cannot drift from later GoForj renders.
func TestRunInstallSynchronizesDurableGuidance(t *testing.T) {
	root := writeGuidanceTestProject(t)
	if _, err := NewInstaller().Install(t.Context(), Options{
		Root:       root,
		Agents:     []string{"codex"},
		Guidelines: boolValue(true),
	}); err != nil {
		t.Fatalf("RunInstall(): %v", err)
	}
	projectConfig, err := project.LoadProjectConfigAt(root)
	if err != nil {
		t.Fatal(err)
	}
	if projectConfig.Render.AgentGuidance != project.AgentGuidanceBaseline {
		t.Fatalf("installed guidance = %q", projectConfig.Render.AgentGuidance)
	}
	if _, err := NewInstaller().Install(t.Context(), Options{
		Root:   root,
		Agents: []string{"codex"},
		Skills: boolValue(true),
	}); err != nil {
		t.Fatalf("RunInstall(skills only): %v", err)
	}
	projectConfig, err = project.LoadProjectConfigAt(root)
	if err != nil {
		t.Fatal(err)
	}
	if projectConfig.Render.AgentGuidance != project.AgentGuidanceNone {
		t.Fatalf("skills-only guidance = %q", projectConfig.Render.AgentGuidance)
	}
	if _, err := os.Stat(filepath.Join(root, "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatalf("skills-only install retained managed AGENTS.md: %v", err)
	}
}

// TestRunInstallDryRunReportsNativeGuidanceWithoutWritingIt keeps host-owned changes visible in the plan.
func TestRunInstallDryRunReportsNativeGuidanceWithoutWritingIt(t *testing.T) {
	root := writeGuidanceTestProject(t)
	result, err := NewInstaller().Install(t.Context(), Options{
		Root:       root,
		Agents:     []string{"codex"},
		Guidelines: boolValue(true),
		DryRun:     true,
	})
	if err != nil {
		t.Fatalf("RunInstall(): %v", err)
	}
	path := filepath.Join(root, "AGENTS.md")
	if !slices.Contains(result.Files, path) {
		t.Fatalf("planned files = %#v, want %s", result.Files, path)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("dry run wrote native guidance: %v", err)
	}
}

// TestPlanGuidanceReportsRemoval keeps disabled native projections visible without mutating them.
func TestPlanGuidanceReportsRemoval(t *testing.T) {
	root := writeGuidanceTestProject(t)
	path := filepath.Join(root, "AGENTS.md")
	if err := os.WriteFile(path, []byte(guidelines.Block("managed")+"\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadGuidanceConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	result, err := applyGuidance(root, cfg, project.AgentGuidanceNone, []string{"codex"}, false, true)
	if err != nil {
		t.Fatalf("PlanGuidance(): %v", err)
	}
	if !slices.Contains(result.Updated, path) || !slices.Contains(result.Removed, path) {
		t.Fatalf("planned removal = %#v", result)
	}
	if !slices.Contains(result.Updated, filepath.Join(root, ".goforj.yml")) {
		t.Fatalf("planned durable selection = %#v", result)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("plan mutated native guidance: %v", err)
	}
}

// TestInstallRejectsMalformedProjectConfig ensures both planning and execution fail before writing any files.
func TestInstallRejectsMalformedProjectConfig(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".goforj.yml"), []byte("render: [invalid\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, dryRun := range []bool{true, false} {
		_, err := NewInstaller().Install(t.Context(), Options{Root: root, Agents: []string{"codex"}, DryRun: dryRun})
		if err == nil || !strings.Contains(err.Error(), "load Project configuration") {
			t.Fatalf("dry run %t: %v", dryRun, err)
		}
		entries, err := os.ReadDir(root)
		if err != nil || len(entries) != 1 || entries[0].Name() != ".goforj.yml" {
			t.Fatalf("files after rejected install: %v, error %v", entries, err)
		}
	}
}

// boolValue returns a distinct explicit CLI surface selection for tests.
func boolValue(value bool) *bool {
	return &value
}

// writeGuidanceTestProject creates the minimum metadata required by the canonical Atlas composer.
func writeGuidanceTestProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	content := "project_name: invoices\nmodule_name: example.com/invoices\nrender:\n  components: [cli, web_api]\n  agent_guidance: baseline\n  goforj_version: 0.1.0\n"
	if err := os.WriteFile(filepath.Join(root, ".goforj.yml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

// readGuidanceTestFile reads one native projection with test-local failure reporting.
func readGuidanceTestFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// TestInstallPreservesProjectYAML checks that updating guidance leaves pending migrations and private file modes intact.
func TestInstallPreservesProjectYAML(t *testing.T) {
	for name, input := range map[string]string{
		"legacy":  "render:\n  queue_driver: redis # keep until render\n  components: {cli: true}\n",
		"alias":   "settings: &defaults {queue_driver: redis}\nrender: *defaults\n",
		"merged":  "defaults: &defaults {render: {queue_driver: redis}}\n<<: *defaults\n",
		"missing": "project_name: demo\n",
		"null":    "render: null\n",
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, ".goforj.yml")
			original := "# Project-owned metadata\n" + input + "---\nother: retained\n"
			if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := NewInstaller().Install(t.Context(), Options{Root: root, Agents: []string{"codex"}, Guidelines: new(true), DryRun: true}); err != nil {
				t.Fatal(err)
			}
			if got := readGuidanceTestFile(t, path); got != original {
				t.Fatal("preview wrote the Project config")
			}
			if _, err := NewInstaller().Install(t.Context(), Options{Root: root, Agents: []string{"codex"}, Guidelines: new(true)}); err != nil {
				t.Fatal(err)
			}
			cfg, err := project.LoadProjectConfigAt(root)
			if err != nil || cfg.Render.AgentGuidance != project.AgentGuidanceBaseline {
				t.Fatalf("reload: %v, %v", cfg, err)
			}
			if strings.Contains(input, "redis") && cfg.Render.LegacyQueueDriver() != "redis" {
				t.Fatalf("lost legacy queue driver in %s", readGuidanceTestFile(t, path))
			}
			got := readGuidanceTestFile(t, path)
			for _, want := range []string{"# Project-owned metadata", "other: retained"} {
				if !strings.Contains(got, want) {
					t.Fatalf("lost %q: %s", want, got)
				}
			}
			stat, err := os.Stat(path)
			if err != nil || stat.Mode().Perm() != 0o600 {
				t.Fatalf("Project mode: %v, %v", stat, err)
			}
		})
	}
}

// TestInstallRejectsIncompleteNativeMarkersBeforeWriting protects files for every agent in a mixed selection.
func TestInstallRejectsIncompleteNativeMarkersBeforeWriting(t *testing.T) {
	root := writeGuidanceTestProject(t)
	file := filepath.Join(root, "CLAUDE.md")
	contents := "<!-- goforj-atlas:start -->\nLocal instructions"
	if err := os.WriteFile(file, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
	before := readGuidanceTestFile(t, filepath.Join(root, ".goforj.yml"))
	for _, dry := range []bool{true, false} {
		_, err := NewInstaller().Install(t.Context(), Options{Root: root, AllAgents: true, DryRun: dry})
		if err == nil || !strings.Contains(err.Error(), "CLAUDE.md") {
			t.Fatalf("missing marker diagnostic: %v", err)
		}
		entries, err := os.ReadDir(root)
		if err != nil || len(entries) != 2 || readGuidanceTestFile(t, file) != contents || readGuidanceTestFile(t, filepath.Join(root, ".goforj.yml")) != before {
			t.Fatalf("partial install: %v, %v", entries, err)
		}
	}
}
