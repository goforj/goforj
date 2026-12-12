package forj

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"goforj.dev/project"
)

// TestCreationSummary keeps the minimal handoff specific to the files and services in the project.
func TestCreationSummary(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	renderer := &ProjectRenderer{workspace: currentProjectRenderWorkspace(t), stats: &renderStats{created: []string{"one", "two"}}, config: &project.Config{ProjectName: "Orbit", Render: project.RenderConfig{Components: project.Components{CLI: true}}}}
	summary := ansi.Strip(renderer.creationSummary("Skip"))
	for _, unexpected := range []string{"cd ", "migrations", "Atlas", "npm", "localhost", "docker-compose", "preserved"} {
		if strings.Contains(summary, unexpected) {
			t.Fatalf("unexpected %q in %s", unexpected, summary)
		}
	}
	if !strings.Contains(summary, "Orbit created   2 files") || !strings.Contains(summary, "forj dev") {
		t.Fatal(summary)
	}
	renderer.workspace.root = filepath.Join(root, "team's app")
	renderer.config.Render.Components = project.DefaultSelectedComponents()
	renderer.config.Dev.Pre = []project.DevTask{{Cmd: "docker-compose up -d"}}
	renderer.stats.skipped = []string{"one", "two"}
	summary = ansi.Strip(renderer.creationSummary("Codex"))
	for _, want := range []string{"Atlas · Codex", "migrations/", "cd " + shellSingleQuote(renderer.workspace.root), "2 existing files preserved", "docker-compose up -d", "Mailpit", "Grafana", "VictoriaMetrics"} {
		if !strings.Contains(summary, want) {
			t.Fatalf("missing %q in %s", want, summary)
		}
	}
}
