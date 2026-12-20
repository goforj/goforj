package forj

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"goforj.dev/internal/coredeps"
	"goforj.dev/internal/logger"
	"goforj.dev/project"
	"goforj.dev/version"
)

// TestCreateGoModCreatesAndThenSkips verifies only a pre-existing module is treated as an ordinary skip.
func TestCreateGoModCreatesAndThenSkips(t *testing.T) {
	renderer := projectRendererForGoModTest(t, "example.com/rendered")
	if err := renderer.createGoMod(); err != nil {
		t.Fatalf("create go.mod: %v", err)
	}
	body, err := os.ReadFile(filepath.Join(renderer.workspace.path(), "go.mod"))
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	if !strings.Contains(string(body), "module example.com/rendered") {
		t.Fatalf("go.mod omitted module name:\n%s", body)
	}

	if err := renderer.createGoMod(); err != nil {
		t.Fatalf("skip existing go.mod: %v", err)
	}
	counts := renderer.stats.counts()
	if counts.created != 1 || counts.skipped != 1 {
		t.Fatalf("go.mod counts = %#v, want one create and one skip", counts)
	}
}

// TestCreateGoModReturnsCommandFailure prevents invalid module configuration from masquerading as an existing file.
func TestCreateGoModReturnsCommandFailure(t *testing.T) {
	renderer := projectRendererForGoModTest(t, "https://github.com/example/new-project")
	err := renderer.createGoMod()
	if err == nil || !strings.Contains(err.Error(), "initialize go.mod: exit status 1") || !strings.Contains(err.Error(), "\n  go: malformed module path") {
		t.Fatalf("createGoMod() error = %v, want formatted command diagnostics", err)
	}
	if _, statErr := os.Stat(filepath.Join(renderer.workspace.path(), "go.mod")); !os.IsNotExist(statErr) {
		t.Fatalf("failed initialization left go.mod behind: %v", statErr)
	}
}

// TestGoModTidyExercisesToolchainBoundary keeps the real Go command covered and ensures hooks use the active renderer workspace.
func TestGoModTidyExercisesToolchainBoundary(t *testing.T) {
	renderer := projectRendererForGoModTest(t, "example.com/rendered")
	moduleSource := []byte("module example.com/rendered\n\ngo 1.25\n\nrequire example.com/unused v0.0.0\n")
	if err := os.WriteFile(filepath.Join(renderer.workspace.path(), "go.mod"), moduleSource, 0o644); err != nil {
		t.Fatalf("write original go.mod: %v", err)
	}

	activeRenderer := projectRendererForGoModTest(t, "example.com/rendered")
	if err := os.WriteFile(filepath.Join(activeRenderer.workspace.path(), "go.mod"), moduleSource, 0o644); err != nil {
		t.Fatalf("write active go.mod: %v", err)
	}
	if err := os.WriteFile(filepath.Join(activeRenderer.workspace.path(), "main.go"), []byte("package rendered\n"), 0o644); err != nil {
		t.Fatalf("write active source: %v", err)
	}

	if err := renderer.tidyModule(activeRenderer); err != nil {
		t.Fatalf("go mod tidy active renderer: %v", err)
	}
	activeModule, err := os.ReadFile(filepath.Join(activeRenderer.workspace.path(), "go.mod"))
	if err != nil {
		t.Fatalf("read active go.mod: %v", err)
	}
	if strings.Contains(string(activeModule), "example.com/unused") {
		t.Fatalf("toolchain hook did not tidy the active renderer workspace:\n%s", activeModule)
	}

	originalModule, err := os.ReadFile(filepath.Join(renderer.workspace.path(), "go.mod"))
	if err != nil {
		t.Fatalf("read original go.mod: %v", err)
	}
	if !strings.Contains(string(originalModule), "example.com/unused") {
		t.Fatalf("toolchain hook tidied the renderer that supplied the hook:\n%s", originalModule)
	}
}

// TestGoModTidyReturnsCommandDiagnostics preserves actionable output when the Go tool rejects a generated module.
func TestGoModTidyReturnsCommandDiagnostics(t *testing.T) {
	renderer := projectRendererForGoModTest(t, "example.com/rendered")
	if err := os.WriteFile(filepath.Join(renderer.workspace.path(), "go.mod"), []byte("not a module file\n"), 0o644); err != nil {
		t.Fatalf("write invalid go.mod: %v", err)
	}

	err := renderer.goModTidy()
	if err == nil || !strings.Contains(err.Error(), "go mod tidy") || !strings.Contains(err.Error(), "\n  go: errors parsing go.mod") || !strings.Contains(err.Error(), "unknown directive") {
		t.Fatalf("goModTidy() error = %v, want command diagnostics", err)
	}
}

// TestCountTidyModulesCountsOnlyGoDiagnostics keeps render summaries independent of unrelated command output.
func TestCountTidyModulesCountsOnlyGoDiagnostics(t *testing.T) {
	stdout := "go: finding module for package example.com/one\nignored output\n"
	stderr := "downloading example.com/two v1.0.0\n\n"
	if got := countTidyModules(stdout, stderr); got != 2 {
		t.Fatalf("countTidyModules() = %d, want 2", got)
	}
}

// TestRenderPropagatesToolchainStageFailures keeps subprocess failures attached to the stage users need to repair.
func TestRenderPropagatesToolchainStageFailures(t *testing.T) {
	sentinel := errors.New("simulated toolchain failure")
	tests := []struct {
		name      string
		want      string
		configure func(*ProjectRenderer)
	}{
		{
			name: "go mod tidy",
			want: "go mod tidy: simulated toolchain failure",
			configure: func(renderer *ProjectRenderer) {
				renderer.tidyModule = func(*ProjectRenderer) error { return sentinel }
			},
		},
		{
			name: "wire generate",
			want: "wire generate: simulated toolchain failure",
			configure: func(renderer *ProjectRenderer) {
				renderer.generateWire = func(*ProjectRenderer) error { return sentinel }
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			config := &project.Config{
				ProjectName:  "Toolchain Failure",
				GoModuleName: "example.com/toolchain-failure",
				Render: project.RenderConfig{
					Components: project.Components{CLI: true},
				},
			}
			if err := writeProjectConfig(filepath.Join(root, ".goforj.yml"), config); err != nil {
				t.Fatalf("write project config: %v", err)
			}
			renderer := unitProjectRenderer(t)
			test.configure(renderer)

			err := renderer.Render(ComponentRenderInput{renderAll: true, root: root})
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Render() error = %v, want %q", err, test.want)
			}
		})
	}
}

// projectRendererForGoModTest binds focused module tests to an explicit temporary workspace.
func projectRendererForGoModTest(t *testing.T, module string) *ProjectRenderer {
	t.Helper()
	workspace, err := resolveProjectRenderWorkspace(t.TempDir())
	if err != nil {
		t.Fatalf("resolve project workspace: %v", err)
	}
	renderer := NewProjectRenderer(logger.NewSilentLogger())
	renderer.config = &project.Config{GoModuleName: module}
	renderer.workspace = workspace
	renderer.stats = &renderStats{}
	return renderer
}

// TestRendererPinsPublishedFramework exercises the module used by external generated code before tidy resolves its imports.
func TestRendererPinsPublishedFramework(t *testing.T) {
	previous, dirty := version.Version, version.Dirty
	version.Dirty = false
	t.Cleanup(func() { version.Version, version.Dirty = previous, dirty })
	for _, tc := range []struct{ name, cli, existing, want string }{
		{"release", "v0.57.0", "", "v0.57.0"},
		{"prerelease", "v0.57.0-rc.1", "", "v0.57.0-rc.1"},
		{"pre-ORM runtime", "dev", "v0.56.0", coredeps.FrameworkModuleFallback},
		{"older commit", "v0.45.6-0.20261208000000-abcdefabcdef", "", coredeps.FrameworkModuleFallback},
		{"older CLI and Project", "v0.45.5", "v0.45.4", coredeps.FrameworkModuleFallback},
		{"upgrade", "v0.57.0", "v0.45.5", "v0.57.0"},
		{"retain newer", "v0.57.0", "v0.58.0", "v0.58.0"},
		{"development", "(devel)", "", coredeps.FrameworkModuleFallback},
		{"dirty checkout", "v0.45.5+dirty", "", coredeps.FrameworkModuleFallback},
	} {
		t.Run(tc.name, func(t *testing.T) {
			version.Version = tc.cli
			renderer := projectRendererForGoModTest(t, "example.com/frameworkpin")
			if err := renderer.createGoMod(); err != nil {
				t.Fatal(err)
			}
			const module = "goforj.dev"
			if tc.existing != "" {
				if err := renderer.workspace.runGoModEdit("-require", module+"@"+tc.existing); err != nil {
					t.Fatal(err)
				}
			}
			if err := renderer.syncCoreLibraries(); err != nil {
				t.Fatal(err)
			}
			state, err := readGoModModuleState(renderer.workspace.path("go.mod"))
			if err != nil {
				t.Fatal(err)
			}
			if got := state.requires[module]; got != tc.want {
				t.Errorf("framework version = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestFrameworkSyncReadsGoModuleSyntax preserves owner pins written with valid quoted paths or tabs.
func TestFrameworkSyncReadsGoModuleSyntax(t *testing.T) {
	const target = "goforj.dev@v0.46.0"
	for _, tc := range []struct {
		name, directives string
		wantError        bool
	}{
		{"quoted newer requirement", "require\t\"goforj.dev\" v0.47.0\n", false},
		{"quoted versioned replacement", "require goforj.dev v0.45.5\nreplace\t\"goforj.dev\" v0.45.5 => ../framework\n", false},
		{"malformed requirement", "require goforj.dev\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "go.mod")
			if err := os.WriteFile(path, []byte("module example.com/project\n"+tc.directives), 0o644); err != nil {
				t.Fatal(err)
			}
			pending, skipped, err := coreModulesNeedingSync(path, []string{target})
			if tc.wantError {
				if err == nil {
					t.Fatal("sync accepted a malformed module requirement")
				}
				return
			}
			if err != nil || len(pending) != 0 || skipped != 1 {
				t.Fatalf("sync pending=%v skipped=%d error=%v", pending, skipped, err)
			}
		})
	}
}

// TestFrameworkUpgradeRetainsLocalMakerMarker updates dependencies for current imports without losing legacy maker migration.
func TestFrameworkUpgradeRetainsLocalMakerMarker(t *testing.T) {
	for _, test := range []struct {
		name, required, ownerSource string
		want                        bool
	}{
		{name: "flat makers without current framework imports", required: "v0.45.6-0.20261209094404-199c0f19e420", want: true},
		{name: "pre makers", required: "v0.45.5", want: true},
		{name: "current framework", required: coredeps.FrameworkModuleMinimum},
		{name: "local registration marker", required: coredeps.FrameworkModuleMinimum, ownerSource: "package app\nimport \"example.com/rendered/internal/makecmd\"\n", want: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			renderer := projectRendererForGoModTest(t, "example.com/rendered")
			writeProjectRendererTestFile(t, renderer.workspace.path("go.mod"), "module example.com/rendered\nrequire goforj.dev "+test.required+"\n")
			if test.ownerSource != "" {
				writeProjectRendererTestFile(t, renderer.workspace.path("app/root_cmd.go"), test.ownerSource)
			}
			got, err := renderer.requiresFrameworkUpgrade(project.DefaultApp())
			if err != nil || got != test.want {
				t.Fatalf("requiresFrameworkUpgrade() = %t, %v; want %t", got, err, test.want)
			}
		})
	}
}

// TestAppTestkitLibraryMinimums checks incremental renders without resolving a module graph.
func TestAppTestkitLibraryMinimums(t *testing.T) {
	for _, tc := range []struct {
		module     string
		components project.Components
	}{
		{"goforj.dev/mail", project.Components{Mail: true}},
		{"goforj.dev/notification", project.Components{Notification: true}},
		{"goforj.dev/queue", project.Components{Jobs: true}},
		{"goforj.dev/storage/storagetest", project.Components{Storage: true}},
	} {
		t.Run(tc.module, func(t *testing.T) {
			r := projectRendererForGoModTest(t, "example.com/desk")
			r.config.Render.Components = tc.components
			app := project.DefaultApp()
			base := "module example.com/desk\nrequire goforj.dev " + coredeps.FrameworkModuleMinimum + "\n"
			require := "require " + tc.module + " "
			old := require + "v0.0.1\n"
			check := func(extra string, want bool) {
				t.Helper()
				writeProjectRendererTestFile(t, r.workspace.path("go.mod"), base+extra)
				got, err := r.requiresFrameworkUpgrade(app)
				if err != nil || got != want {
					t.Fatalf("upgrade with %q = %t, %v, want %t", extra, got, err, want)
				}
			}
			check("", false)
			r.config.Render.Components.WebAPI = true
			check("", true)
			check(old, true)
			// Exercise the actual upgrade without a second project build per library.
			if err := r.syncCoreLibraries(); err != nil {
				t.Fatal(err)
			}
			if pending, err := r.requiresFrameworkUpgrade(app); err != nil || pending {
				t.Fatalf("still needs an upgrade after syncing %s: pending=%t, err=%v", tc.module, pending, err)
			}
			check(require+coredeps.MustVersionFor(tc.module)+"\n", false)
			check(require+"v0.99.0\n", false)
			check(old+"replace "+tc.module+" => ../local\n", false)
			check(old+"replace "+tc.module+" v0.0.1 => ../local\n", false)
		})
	}
}
