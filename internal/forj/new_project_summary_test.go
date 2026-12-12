package forj

import (
	"os"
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
	for _, unexpected := range []string{"forj dev", "cd ", "migrations", "Atlas", "npm", "localhost", "docker-compose", "preserved"} {
		if strings.Contains(summary, unexpected) {
			t.Fatalf("unexpected %q in %s", unexpected, summary)
		}
	}
	if !strings.Contains(summary, "Orbit created   2 files") || !strings.Contains(summary, "go run ./cmd/app --help") {
		t.Fatal(summary)
	}
	renderer.workspace.root = filepath.Join(root, "team's app")
	renderer.config.Render.Components = project.DefaultSelectedComponents()
	renderer.config.Dev.Apps = map[string]project.DevApp{"app": {}}
	renderer.config.Dev.Pre = []project.DevTask{{Cmd: "docker-compose up -d"}}
	renderer.stats.skipped = []string{"one", "two"}
	summary = ansi.Strip(renderer.creationSummary("Codex"))
	for _, want := range []string{"forj dev", "Atlas · Codex", "migrations/", "cd " + shellSingleQuote(renderer.workspace.root), "2 existing files preserved", "docker-compose up -d", "Mailpit", "Grafana", "VictoriaMetrics"} {
		if !strings.Contains(summary, want) {
			t.Fatalf("missing %q in %s", want, summary)
		}
	}
}

// TestStartupInstructions keeps scripted and interactive creation aligned with the dev command.
func TestStartupInstructions(t *testing.T) {
	for _, tc := range []struct {
		name string
		dev  project.DevConfig
		want string
	}{
		{"commands", project.DevConfig{}, "go run ./cmd/app --help"},
		{"app", project.DevConfig{Apps: map[string]project.DevApp{"app": {}}}, "forj dev"},
		{"watch", project.DevConfig{Watches: []project.DevWatch{{Name: "web"}}}, "forj dev"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			tc.dev.Pre = []project.DevTask{{Cmd: "docker-compose up -d"}}
			renderer := &ProjectRenderer{workspace: currentProjectRenderWorkspace(t), stats: &renderStats{}, config: &project.Config{Dev: tc.dev}}
			if err := renderer.writeTemplatesOnce([]string{"README.md.tmpl"}); err != nil {
				t.Fatal(err)
			}
			readme, err := os.ReadFile("README.md")
			if err != nil {
				t.Fatal(err)
			}
			for _, output := range []string{string(readme), renderer.creationSummary("Skip"), strings.Join(renderer.nextSteps(), " ")} {
				if !strings.Contains(output, tc.want) || (tc.name == "commands" && strings.Contains(output, "forj dev")) {
					t.Fatalf("expected %q in %s", tc.want, output)
				}
			}
			if !strings.Contains(renderer.creationSummary("Skip"), "docker-compose up -d") {
				t.Fatal("missing service startup instructions")
			}
		})
	}
}
