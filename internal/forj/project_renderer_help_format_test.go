package forj

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"goforj.dev/internal/forj/makeapp"
	"goforj.dev/project"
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
				assertProjectRendererFileContains(t, filepath.Join(root, path), `"goforj.dev/cli/help"`, "help."+helpFormatterFunc(format))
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
					if strings.Contains(string(source), "goforj.dev/cli/help") {
						t.Fatalf("%s still imports framework help", path)
					}
					if !strings.Contains(string(source), `help "example.com/shared-help/internal/konghelp"`) {
						t.Fatalf("%s does not import the local formatter as help", path)
					}
					if !strings.Contains(string(source), "help."+helpFormatterFunc(format)) {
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
				assertProjectRendererFileContains(t, filepath.Join(root, path), `"goforj.dev/cli/help"`, "help."+helpFormatterFunc(format))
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
			got, err := workspace.hasLocalKongHelp()
			if err != nil || got != (kind == "source") {
				t.Fatalf("hasLocalKongHelp() = %v, %v for %s", got, err, kind)
			}
		})
	}
}

// TestRenamedLocalKongHelpPreservesAppImports keeps owner formatters active without the stock marker filename.
func TestRenamedLocalKongHelpPreservesAppImports(t *testing.T) {
	root := t.TempDir()
	config := &project.Config{
		GoModuleName: "example.com/owner-help",
		Render:       project.RenderConfig{Components: project.Components{CLI: true}},
		Apps:         map[string]project.AppConfig{"worker": {Components: project.Components{CLI: true}}},
	}
	data, err := yaml.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	writeProjectRendererTestFile(t, filepath.Join(root, ".goforj.yml"), string(data))
	const source = "package konghelp\n\n// FrameworkFormatter preserves owner output.\nvar FrameworkFormatter = func() {}\n"
	writeProjectRendererTestFile(t, filepath.Join(root, "internal/konghelp/owner_linux.go"), source)
	for range 2 {
		if err := unitProjectRenderer(t).Render(ComponentRenderInput{renderAll: true, root: root}); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{"app/wire/app.go", "app/worker/wire/app.go", "internal/cmd/preboot.go"} {
			assertProjectRendererFileContains(t, filepath.Join(root, path), `help "example.com/owner-help/internal/konghelp"`)
			assertProjectRendererFileNotContains(t, filepath.Join(root, path), `"goforj.dev/cli/help"`)
		}
		got, err := os.ReadFile(filepath.Join(root, "internal/konghelp/owner_linux.go"))
		if err != nil || string(got) != source {
			t.Fatalf("owner source changed: %v", err)
		}
	}
}

// TestBrokenLocalKongHelpLeavesProjectUntouched rejects owner errors before full or additional-App publication.
func TestBrokenLocalKongHelpLeavesProjectUntouched(t *testing.T) {
	for _, incremental := range []bool{false, true} {
		t.Run(fmt.Sprint(incremental), func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			config := &project.Config{GoModuleName: "example.com/broken-help", Render: project.RenderConfig{Components: project.Components{CLI: true}}}
			if err := writeProjectConfig(".goforj.yml", config); err != nil {
				t.Fatal(err)
			}
			writeProjectRendererTestFile(t, "internal/konghelp/owner.go", "package konghelp\nfunc FrameworkFormatter(\n")
			before := openAPIUpgradeSnapshot(t, root)
			renderer := unitProjectRenderer(t)
			var err error
			if incremental {
				err = renderer.RenderAppOnly(project.DefaultNamedApp("worker"), makeapp.RenderOptions{Components: project.Components{CLI: true}, SkipWire: true})
			} else {
				err = renderer.Render(ComponentRenderInput{renderAll: true})
			}
			if err == nil || !strings.Contains(err.Error(), "inspect local CLI help") {
				t.Fatalf("expected owner source error, got %v", err)
			}
			if !reflect.DeepEqual(before, openAPIUpgradeSnapshot(t, root)) {
				t.Fatal("rejected render changed Project files")
			}
		})
	}
}

// TestLocalKongHelpRecognizesOnlyProductionAPIs covers cleanup remnants and alternate owner declaration forms.
func TestLocalKongHelpRecognizesOnlyProductionAPIs(t *testing.T) {
	for _, test := range []struct {
		name  string
		files map[string]string
		want  bool
	}{
		{name: "test-only API", files: map[string]string{"owner_test.go": "package konghelp\nfunc FrameworkFormatter() {}\n"}},
		{name: "documentation only", files: map[string]string{"help_doc.go": "// Package konghelp documents owner help.\npackage konghelp\n"}},
		{name: "ignored marker", files: map[string]string{"help.go": "//go:build ignore\n\npackage konghelp\nfunc FrameworkFormatter() {}\n"}},
		{name: "tagged owner", files: map[string]string{"formatter_windows.go": "//go:build windows && owner\n\npackage konghelp\nfunc FrameworkFormatter() {}\n"}, want: true},
		{name: "split API", files: map[string]string{"framework.go": "package konghelp\nfunc FrameworkFormatter() {}\n", "external.go": "package konghelp\nvar ExternalCLIFormatter = FrameworkFormatter\n"}, want: true},
		{name: "method only", files: map[string]string{"owner.go": "package konghelp\ntype Owner struct{}\nfunc (Owner) FrameworkFormatter() {}\n"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			for name, source := range test.files {
				writeProjectRendererTestFile(t, filepath.Join(root, "internal/konghelp", name), source)
			}
			got, err := (projectRenderWorkspace{root: root}).hasLocalKongHelp()
			if err != nil || got != test.want {
				t.Fatalf("hasLocalKongHelp() = %t, %v; want %t", got, err, test.want)
			}
		})
	}
}

// TestPrepareTemplateDataScopesLocalCLIHelp avoids inspecting owner sources for templates that never import CLI help.
func TestPrepareTemplateDataScopesLocalCLIHelp(t *testing.T) {
	root := t.TempDir()
	renderer := unitProjectRenderer(t)
	renderer.workspace = projectRenderWorkspace{root: root}
	config := &project.Config{GoModuleName: "example.com/owner-help", Render: project.RenderConfig{Components: project.Components{CLI: true}}}
	path := filepath.Join(root, "internal/konghelp/owner.go")
	writeProjectRendererTestFile(t, path, "package konghelp\nfunc FrameworkFormatter(\n")
	if _, err := renderer.prepareTemplateData("internal/logger/logger.go.tmpl", config); err != nil {
		t.Fatalf("unrelated template inspected local help: %v", err)
	}
	for _, tmpl := range []string{"wire/app.go.tmpl", "internal/cmd/preboot.go.tmpl"} {
		if _, err := renderer.prepareTemplateData(tmpl, config); err == nil || !strings.Contains(err.Error(), "inspect local CLI help") {
			t.Fatalf("%s ignored broken owner help: %v", tmpl, err)
		}
	}
	writeProjectRendererTestFile(t, path, "package konghelp\nfunc FrameworkFormatter() {}\n")
	for _, tmpl := range []string{"wire/app.go.tmpl", "internal/cmd/preboot.go.tmpl", "internal/logger/logger.go.tmpl"} {
		data, err := renderer.prepareTemplateData(tmpl, config)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := data.(templateRenderConfig).LocalKongHelp, tmpl != "internal/logger/logger.go.tmpl"; got != want {
			t.Fatalf("%s: LocalKongHelp=%t, want %t", tmpl, got, want)
		}
	}
}

// TestHelpImportCanRepairGeneratedSource keeps stale output from blocking its own replacement.
func TestHelpImportCanRepairGeneratedSource(t *testing.T) {
	root := t.TempDir()
	renderer := unitProjectRenderer(t)
	renderer.workspace = projectRenderWorkspace{root: root}
	config := &project.Config{GoModuleName: "example.com/repair"}
	for _, tc := range []struct{ tmpl, dir, pkg string }{
		{"wire/app.go.tmpl", "app/wire", "wire"},
		{"internal/cmd/preboot.go.tmpl", "internal/cmd", "cmd"},
	} {
		t.Run(tc.pkg, func(t *testing.T) {
			broken := "package " + tc.pkg + "\nfunc incomplete(\n"
			dir := filepath.Join(root, tc.dir)
			writeProjectRendererTestFile(t, filepath.Join(dir, strings.TrimSuffix(filepath.Base(tc.tmpl), ".tmpl")), broken)
			if _, err := renderer.prepareTemplateData(tc.tmpl, config); err != nil {
				t.Fatalf("stale generated source blocked rendering: %v", err)
			}
			writeProjectRendererTestFile(t, filepath.Join(dir, "owner.go"), "package "+tc.pkg+"\nvar help int\nfunc incomplete(\n")
			writeProjectRendererTestFile(t, filepath.Join(dir, "owner_test.go"), "// unfinished test file\n")
			data, err := renderer.prepareTemplateData(tc.tmpl, config)
			if err != nil {
				t.Fatal(err)
			}
			if got := data.(templateRenderConfig).HelpImportAlias; got != "helppkg" {
				t.Fatalf("alias = %q, want helppkg to preserve the owner's help declaration", got)
			}
		})
	}
}
