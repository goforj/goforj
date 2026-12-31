package forj

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"goforj.dev/console"
	"goforj.dev/internal/clioutput"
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
	for _, want := range []string{"forj dev", "Atlas · Codex", "migrations/", "cd " + clioutput.ShellQuote(renderer.workspace.root), "2 existing files preserved", "forj up", "Mailpit", "Grafana", "VictoriaMetrics"} {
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
			if !strings.Contains(renderer.creationSummary("Skip"), "forj up") {
				t.Fatal("missing service startup instructions")
			}
		})
	}
}

// TestDeploymentReadme shows source commands only when a generated Project can run a service.
func TestDeploymentReadme(t *testing.T) {
	for _, components := range []project.Components{{CLI: true}, {CLI: true, WebAPI: true}, {CLI: true, Jobs: true}, {CLI: true, Scheduler: true}} {
		t.Chdir(t.TempDir())
		renderer := &ProjectRenderer{workspace: currentProjectRenderWorkspace(t), stats: &renderStats{}, config: &project.Config{Render: project.RenderConfig{Components: components}}}
		initializeDefaultResourceStateForTest(t, renderer)
		if err := renderer.writeTemplatesOnce([]string{"README.md.tmpl"}); err != nil {
			t.Fatal(err)
		}
		readme, err := os.ReadFile("README.md")
		if err != nil {
			t.Fatal(err)
		}
		for _, hint := range []string{
			"https://goforj.dev/operations/", "forj deploy --dry-run", "forj deploy:status", "forj use production\n",
			"forj use production about", "forj use local", "deploy.yaml", "deploy/<target>/.env",
			"forj deploy:settings --out", "forj deploy:rollback", "even for code-only updates", "forj deploy --target production --revision",
			"After a push workflow named `CI` exists for `main`", "forj deploy:ci --target production",
			"deploys only after `CI` succeeds", "--workflow Tests", "--branch stable",
			"Replace `production` with your target name in `deploy.yaml`",
			"forj deploy:ci --target production --on push", "regenerate its workflow",
			"production services from `.goforj.yml`", "absolute paths on the Docker host",
			"`forj-deploy.yml`", "`forj-deploy-<target>.yml`",
		} {
			if strings.Contains(string(readme), hint) != components.HasRuntime() {
				t.Fatalf("unexpected deployment instructions for %q: %s", hint, readme)
			}
		}
		if err := renderer.writeTemplatesOnce([]string{"README.md.tmpl"}); err != nil {
			t.Fatal(err)
		}
		rerendered, err := os.ReadFile("README.md")
		if err != nil || string(rerendered) != string(readme) {
			t.Fatalf("README changed on a second render: %v", err)
		}

	}
}

// TestNamedOnlyDeploymentReadme covers Projects whose default App is a CLI and cannot answer deployed App commands.
func TestNamedOnlyDeploymentReadme(t *testing.T) {
	t.Chdir(t.TempDir())
	config := &project.Config{
		Render: project.RenderConfig{Components: project.Components{CLI: true}},
		Apps: map[string]project.AppConfig{"jobs": {Components: project.Components{CLI: true, Jobs: true}}},
	}
	renderer := &ProjectRenderer{workspace: currentProjectRenderWorkspace(t), stats: &renderStats{}, config: config}
	initializeDefaultResourceStateForTest(t, renderer)
	if err := renderer.writeTemplatesOnce([]string{"README.md.tmpl"}); err != nil {
		t.Fatal(err)
	}
	readme, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, output := range []string{string(readme), renderer.creationSummary("Skip"), strings.Join(renderer.nextSteps(), "\n")} {
		if !strings.Contains(output, "forj deploy --dry-run") || strings.Contains(output, "forj use production about") {
			t.Fatalf("deployment help assumes the default App runs a service: %s", output)
		}
	}
	if !strings.Contains(string(readme), "forj use production ps") {
		t.Fatalf("missing one-off service inspection: %s", readme)
	}
}

// TestWizardSummaryEmphasis keeps the handoff distinct from routine labeled messages.
func TestWizardSummaryEmphasis(t *testing.T) {
	old := console.Default()
	t.Cleanup(func() { console.SetDefault(old) })
	marks := clioutput.Labels(console.DefaultMarks())
	renderer := ProjectRenderer{config: &project.Config{ProjectName: "Ledger"}, workspace: projectRenderWorkspace{root: "./ledger"}, stats: &renderStats{created: []string{"a", "b"}}}
	renderer.config.Render.Components = project.Components{Mail: true, Docker: true}
	renderer.config.Dev.Apps = map[string]project.DevApp{"app": {}}
	for _, enabled := range []bool{true, false} {
		console.SetDefault(console.New(console.Config{Marks: &marks, UnicodeEnabled: &enabled, ColorEnabled: &enabled}))
		got := renderer.creationSummary("Skip")
		if strings.Contains(got, "Done") {
			t.Fatal(got)
		}
		if enabled {
			for _, want := range []string{console.Style("Ledger created", console.StyleBold), console.Style("2 files", console.ColorGray), console.Style("forj dev", console.StyleBold), console.Style("http://localhost:8025", console.StyleBold)} {
				if !strings.Contains(got, want) {
					t.Fatalf("missing %q in %q", want, got)
				}
			}
		} else if strings.Contains(got, "\x1b") || !strings.HasPrefix(got, " + Ledger created   2 files") {
			t.Fatal(got)
		}
	}
}

// TestComponentErrorIndent checks the rendered panel, including wrapped continuations.
func TestComponentErrorIndent(t *testing.T) {
	for _, width := range []int{38, 88, 0} {
		m := initialModelWithOptions(newProjectModelOptions{})
		m.stage = StageSelectComponents
		m.termWidth = width
		m.errorMsg = "That component is still required by another selected component."
		lines := strings.Split(ansi.Strip(m.View().Content), "\n")
		found := false
		for _, line := range lines {
			if strings.Contains(line, "Error ") {
				found = true
			}
			if !found {
				continue
			}
			if strings.Contains(line, "╰") {
				break
			}
			if !strings.HasPrefix(line, " │ ") || !strings.HasSuffix(line, " │") || ansi.StringWidth(line) != wizardPanelWidth(width)+1 {
				t.Fatalf("width %d: %q", width, line)
			}
		}
		if !found {
			t.Fatalf("missing component error at %d columns", width)
		}
	}
}

// TestAtlasSessionHint keeps agent setup advice beside the installation summary and above the next steps.
func TestAtlasSessionHint(t *testing.T) {
	renderer := ProjectRenderer{config: &project.Config{ProjectName: "Ledger"}, stats: &renderStats{}}
	for _, changed := range []bool{false, true} {
		summary := ansi.Strip(renderer.creationSummary("Codex · guidelines, skills, MCP" + atlasSessionHint(changed)))
		want := "   Atlas · Codex · guidelines, skills, MCP"
		if changed {
			want += " · Start a new agent session"
		}
		if !strings.Contains(summary, "\n"+want+"\n\n   Review .env") || strings.Contains(summary, "config.toml") {
			t.Fatalf("changed=%t: %s", changed, summary)
		}
	}
}

// TestAuthorizationInstructions keeps the first command specific to the selected App components.
func TestAuthorizationInstructions(t *testing.T) {
	for _, tc := range []struct {
		name       string
		components project.Components
		command    string
	}{
		{"without authorization", project.Components{CLI: true, WebAPI: true}, ""},
		{"policy", project.Components{CLI: true, Authorization: true}, "forj make:policy articles:edit"},
		{"custom identity", project.Components{CLI: true, WebAPI: true, Authorization: true}, "forj route:list --json"},
		{"roles", project.Components{CLI: true, WebAPI: true, Auth: true, RBAC: true, DatabaseSQLite: true}, "forj route:list --json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			components := tc.components.WithResolvedDependencies()
			renderer := projectRendererForTest(t, &project.Config{Render: project.RenderConfig{Components: components}})
			renderer.stats = &renderStats{}
			initializeDefaultResourceStateForTest(t, renderer)
			if err := renderer.writeTemplatesOnce([]string{"README.md.tmpl"}); err != nil {
				t.Fatal(err)
			}
			readme, err := os.ReadFile("README.md")
			if err != nil {
				t.Fatal(err)
			}
			steps := strings.Join(renderer.nextSteps(), "\n")
			for _, text := range []string{string(readme), steps} {
				if tc.command != "" && !strings.Contains(text, tc.command) {
					t.Errorf("missing %s in %s", tc.command, text)
				}
				if !components.Authorization && (strings.Contains(text, "make:policy") || strings.Contains(text, "authorization_http.go")) {
					t.Error("suggested authorization without opting in")
				}
			}
			if strings.Contains(string(readme), "grants.Require(") != (components.Auth && components.RBAC) || strings.Contains(string(readme), "app/rbac.go") != components.RBAC {
				t.Errorf("role instructions do not match the selected components: %s", readme)
			}
		})
	}
}

// TestDeploymentHint makes the preview discoverable without suggesting a live deploy during setup.
func TestDeploymentHint(t *testing.T) {
	renderer := ProjectRenderer{config: &project.Config{}, workspace: currentProjectRenderWorkspace(t), stats: &renderStats{}}
	for _, c := range []project.Components{{}, {CLI: true}, {WebAPI: true}, {WebUI: true}, {Jobs: true}, {Scheduler: true}} {
		renderer.config.Render.Components = c
		for _, output := range []string{renderer.creationSummary("Skip"), strings.Join(renderer.nextSteps(), "\n")} {
			if strings.Contains(output, "forj deploy --dry-run") != c.HasRuntime() {
				t.Fatalf("unexpected deployment guidance in %s", output)
			}
		}
	}
}
