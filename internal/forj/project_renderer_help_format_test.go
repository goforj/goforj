package forj

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/goforj/goforj/project"
	"gopkg.in/yaml.v3"
)

func TestTemplateDataForAppUsesExternalCLIHelpFormatter(t *testing.T) {
	workspace := currentProjectRenderWorkspace(t)
	config := &project.Config{
		Render: project.RenderConfig{
			Components: project.Components{CLI: true},
			HelpFormat: project.HelpFormatExternalCLI,
		},
	}

	data := workspace.templateDataForApp(config, project.DefaultApp())
	if data.HelpFormatterFunc != "ExternalCLIFormatter" {
		t.Fatalf("HelpFormatterFunc = %q, want ExternalCLIFormatter", data.HelpFormatterFunc)
	}
	if data.HelpCommandFunc != "PrintExternalCLICommandHelp" {
		t.Fatalf("HelpCommandFunc = %q, want PrintExternalCLICommandHelp", data.HelpCommandFunc)
	}
}

func TestTemplateDataForAppUsesGuidedHelpFormatter(t *testing.T) {
	workspace := currentProjectRenderWorkspace(t)
	config := &project.Config{
		Render: project.RenderConfig{
			Components: project.Components{CLI: true},
			HelpFormat: project.HelpFormatGuided,
		},
	}

	data := workspace.templateDataForApp(config, project.DefaultApp())
	if data.HelpFormatterFunc != "GuidedFormatter" {
		t.Fatalf("HelpFormatterFunc = %q, want GuidedFormatter", data.HelpFormatterFunc)
	}
	if data.HelpCommandFunc != "PrintGuidedCommandHelp" {
		t.Fatalf("HelpCommandFunc = %q, want PrintGuidedCommandHelp", data.HelpCommandFunc)
	}
}

func TestTemplateDataForAppPreservesExternalCLIHelpFormatterWithOtherComponents(t *testing.T) {
	workspace := currentProjectRenderWorkspace(t)
	config := &project.Config{
		Render: project.RenderConfig{
			Components: project.Components{CLI: true, WebAPI: true},
			HelpFormat: project.HelpFormatExternalCLI,
		},
	}

	data := workspace.templateDataForApp(config, project.DefaultApp())
	if data.HelpFormatterFunc != "ExternalCLIFormatter" {
		t.Fatalf("HelpFormatterFunc = %q, want ExternalCLIFormatter", data.HelpFormatterFunc)
	}
	if data.HelpCommandFunc != "PrintExternalCLICommandHelp" {
		t.Fatalf("HelpCommandFunc = %q, want PrintExternalCLICommandHelp", data.HelpCommandFunc)
	}
}

func TestTemplateDataForAppSeparatesAppSelectionFromProjectEnvelope(t *testing.T) {
	workspace := currentProjectRenderWorkspace(t)
	config := &project.Config{
		Render: project.RenderConfig{Components: project.Components{CLI: true, WebAPI: true, DatabaseMySQL: true}},
		Apps: map[string]project.AppConfig{
			"worker": {Components: project.Components{CLI: true, Jobs: true}},
		},
	}

	defaultData := workspace.templateDataForApp(config, project.DefaultApp())
	if defaultData.Components.Jobs {
		t.Fatalf("default App inherited named-App jobs: %#v", defaultData.Components)
	}
	if !defaultData.ProjectComponents.Jobs || !defaultData.ProjectComponents.WebAPI {
		t.Fatalf("project envelope omitted App capabilities: %#v", defaultData.ProjectComponents)
	}

	workerData := workspace.templateDataForApp(config, project.DefaultNamedApp("worker"))
	if !workerData.Components.Jobs || workerData.Components.WebAPI || workerData.Components.HasDatabase() {
		t.Fatalf("worker App components leaked from the default App: %#v", workerData.Components)
	}
	if workerData.ProjectComponents != defaultData.ProjectComponents {
		t.Fatalf("App templates received different project envelopes: default=%#v worker=%#v", defaultData.ProjectComponents, workerData.ProjectComponents)
	}
}

// TestSetAppConfigDoesNotPromoteNamedCapabilitiesIntoDefaultApp verifies make:app persists only App-local participation.
func TestSetAppConfigDoesNotPromoteNamedCapabilitiesIntoDefaultApp(t *testing.T) {
	defaultComponents := project.Components{CLI: true, WebAPI: true, DatabaseMySQL: true, Docker: true}
	renderer := &ProjectRenderer{workspace: currentProjectRenderWorkspace(t), config: &project.Config{
		Render: project.RenderConfig{Components: defaultComponents},
	}}

	changed, err := renderer.setAppConfig(
		"reporting",
		project.Components{CLI: true, WebAPI: true, DatabasePostgres: true, Jobs: true},
		project.StarterKitNone,
		nil,
		project.HelpFormatFramework,
	)
	if err != nil {
		t.Fatalf("setAppConfig returned error: %v", err)
	}
	if !changed {
		t.Fatal("named App did not report a widened project envelope")
	}
	if renderer.config.Render.Components != defaultComponents {
		t.Fatalf("named App changed the default App selection: %#v", renderer.config.Render.Components)
	}
	envelope := project.ProjectComponents(renderer.config)
	if !envelope.DatabaseMySQL || !envelope.DatabasePostgres || !envelope.Jobs {
		t.Fatalf("derived project envelope omitted named-App support: %#v", envelope)
	}
}

// TestSetAppConfigNormalizesImplicitDatabaseAgainstDefaultApp verifies an existing sibling cannot choose a new App's database.
func TestSetAppConfigNormalizesImplicitDatabaseAgainstDefaultApp(t *testing.T) {
	renderer := &ProjectRenderer{workspace: currentProjectRenderWorkspace(t), config: &project.Config{
		Render: project.RenderConfig{Components: project.Components{CLI: true}},
		Apps: map[string]project.AppConfig{
			"reporting": {Components: project.Components{CLI: true, DatabasePostgres: true}},
		},
	}}

	changed, err := renderer.setAppConfig(
		"accounts",
		project.Components{CLI: true, Auth: true},
		project.StarterKitNone,
		nil,
		project.HelpFormatFramework,
	)
	if err != nil {
		t.Fatalf("setAppConfig returned error: %v", err)
	}
	if !changed {
		t.Fatal("accounts App did not widen the shared database support")
	}
	accounts := renderer.config.Apps["accounts"].Components
	if !accounts.DatabaseMySQL || accounts.DatabasePostgres {
		t.Fatalf("persisted accounts database leaked from reporting App: %#v", accounts)
	}
	rendered := appRenderComponents(renderer.config, project.DefaultNamedApp("accounts"))
	if rendered.DatabaseMySQL != accounts.DatabaseMySQL || rendered.DatabasePostgres != accounts.DatabasePostgres {
		t.Fatalf("rendered accounts components = %#v, want persisted selection %#v", rendered, accounts)
	}
	envelope := project.ProjectComponents(renderer.config)
	if !envelope.DatabaseMySQL || !envelope.DatabasePostgres {
		t.Fatalf("shared database envelope = %#v, want MySQL and Postgres", envelope)
	}
}

// TestAppRenderComponentsResolvesDefaultAppDependencies keeps direct App projections aligned with full renders.
func TestAppRenderComponentsResolvesDefaultAppDependencies(t *testing.T) {
	config := &project.Config{
		Render: project.RenderConfig{
			Components: project.Components{Auth: true},
		},
	}

	components := appRenderComponents(config, project.DefaultApp())
	if !components.Cache {
		t.Fatalf("default App dependencies omitted Cache: %#v", components)
	}
	if config.Render.Components.Cache {
		t.Fatalf("default App projection mutated persisted components: %#v", config.Render.Components)
	}
}

// TestRenderUsesSharedHelpPreservesOwnerSources verifies fresh and repeat renders for every formatter.
func TestRenderUsesSharedHelpPreservesOwnerSources(t *testing.T) {
	for _, format := range []project.HelpFormat{project.HelpFormatFramework, project.HelpFormatExternalCLI, project.HelpFormatGuided} {
		t.Run(string(format), func(t *testing.T) {
			root := t.TempDir()
			config := &project.Config{
				ProjectName: "Shared Help", GoModuleName: "example.com/shared-help",
				Render: project.RenderConfig{Components: project.Components{CLI: true}, HelpFormat: format},
				Apps:   map[string]project.AppConfig{"worker": {Components: project.Components{CLI: true}, HelpFormat: format}},
			}
			data, err := yaml.Marshal(config)
			if err != nil {
				t.Fatal(err)
			}
			writeProjectRendererTestFile(t, filepath.Join(root, ".goforj.yml"), string(data))
			renderer := unitProjectRenderer(t)
			input := ComponentRenderInput{renderAll: true, root: root}
			if err := renderer.Render(input); err != nil {
				t.Fatal(err)
			}
			assertProjectRendererTestFileMissing(t, filepath.Join(root, "internal/konghelp"))
			for _, path := range []string{"app/wire/app.go", "app/worker/wire/app.go", "internal/cmd/preboot.go"} {
				assertProjectRendererFileContains(t, filepath.Join(root, path), `"github.com/goforj/goforj/clihelp"`, "clihelp."+helpFormatterFunc(format))
				assertProjectRendererFileNotContains(t, filepath.Join(root, path), `"example.com/shared-help/internal/konghelp"`)
			}
			ownerFiles := map[string]string{
				"internal/konghelp/help.go":   "package konghelp\n\n// Preview is application-customized legacy help.\nfunc Preview(format string) string { return format }\n",
				"internal/konghelp/custom.go": "package konghelp\n\n// CustomTitle supplies owner-authored help.\nconst CustomTitle = \"Owner help\"\n",
				"app/owner_help.go":           "package app\n\nimport \"example.com/shared-help/internal/konghelp\"\n\n// OwnerHelp preserves an application-owned help import.\nvar OwnerHelp = konghelp.Preview(\"owner\")\n",
			}
			for path, content := range ownerFiles {
				writeProjectRendererTestFile(t, filepath.Join(root, path), content)
			}
			generated := map[string]string{}
			for attempt := range 2 {
				if err := renderer.Render(input); err != nil {
					t.Fatal(err)
				}
				for _, path := range []string{"app/wire/app.go", "app/worker/wire/app.go", "internal/cmd/preboot.go"} {
					source, err := os.ReadFile(filepath.Join(root, path))
					if err != nil {
						t.Fatal(err)
					}
					if strings.Contains(string(source), "github.com/goforj/goforj/clihelp") || !strings.Contains(string(source), "example.com/shared-help/internal/konghelp") {
						t.Fatalf("%s does not preserve local help", path)
					}
					if !strings.Contains(string(source), `clihelp "example.com/shared-help/internal/konghelp"`) {
						t.Fatalf("%s lost legacy import alias", path)
					}
					if !strings.Contains(string(source), "clihelp."+helpFormatterFunc(format)) {
						t.Fatalf("%s lost formatter %s", path, format)
					}
					if attempt == 0 {
						generated[path] = string(source)
					} else if generated[path] != string(source) {
						t.Fatalf("rerender changed %s", path)
					}
				}
				for path, want := range ownerFiles {
					got, err := os.ReadFile(filepath.Join(root, path))
					if err != nil {
						t.Fatal(err)
					}
					if string(got) != want {
						t.Fatalf("rerender changed owner file %s", path)
					}
				}
			}
			if err := os.Rename(filepath.Join(root, "internal/konghelp"), filepath.Join(root, "legacy-help")); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(filepath.Join(root, "app/owner_help.go")); err != nil {
				t.Fatal(err)
			}
			if err := renderer.Render(input); err != nil {
				t.Fatal(err)
			}
			for _, path := range []string{"app/wire/app.go", "app/worker/wire/app.go", "internal/cmd/preboot.go"} {
				assertProjectRendererFileContains(t, filepath.Join(root, path), `"github.com/goforj/goforj/clihelp"`, "clihelp."+helpFormatterFunc(format))
				assertProjectRendererFileNotContains(t, filepath.Join(root, path), `"example.com/shared-help/internal/konghelp"`)
			}

		})
	}
}

// TestLocalKongHelpRequiresFormatterSource distinguishes a previous formatter from unrelated package files.
func TestLocalKongHelpRequiresFormatterSource(t *testing.T) {
	for _, kind := range []string{"missing", "unrelated", "source", "directory"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			switch kind {
			case "unrelated":
				writeProjectRendererTestFile(t, filepath.Join(root, "internal/konghelp/custom.go"), "package konghelp\n")
			case "source":
				writeProjectRendererTestFile(t, filepath.Join(root, "internal/konghelp/help.go"), "package konghelp\n")
			case "directory":
				if err := os.MkdirAll(filepath.Join(root, "internal/konghelp/help.go"), 0755); err != nil {
					t.Fatal(err)
				}
			}
			workspace := projectRenderWorkspace{root: root}
			if got := workspace.hasLocalKongHelp(); got != (kind == "source") {
				t.Fatalf("hasLocalKongHelp() = %v for %s", got, kind)
			}
		})
	}
}
