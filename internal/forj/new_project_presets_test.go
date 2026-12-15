package forj

import (
	"path/filepath"
	"strings"
	"testing"

	"charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"goforj.dev/project"
)

// TestPresetRoutes checks the defaults through confirmation without creating a project.
func TestPresetRoutes(t *testing.T) {
	for i, want := range []project.Components{
		project.DefaultSelectedComponents(),
		{CLI: true, WebAPI: true, WebUI: true, Auth: true, Mail: true, Cache: true, DatabaseSQLite: true},
		{CLI: true, WebAPI: true, DatabaseSQLite: true},
		{CLI: true},
		{CLI: true},
	} {
		t.Run(wizardPresets[i].label, func(t *testing.T) {
			m := initialModel()
			key := func(code rune) { next, _ := m.Update(tea.KeyPressMsg{Code: code}); m = next.(model) }
			m.projectInput.SetValue("Orbit")
			key(tea.KeyEnter)
			m.moduleInput.SetValue("example.com/orbit")
			key(tea.KeyEnter)
			for range i {
				key(tea.KeyDown)
			}
			key(tea.KeyEnter)
			if i == 4 {
				if m.stage != StageSelectComponents || !m.picker.grouped {
					t.Fatal(m.stage)
				}
				key(tea.KeyEnter)
			}
			if *m.components() != want {
				t.Fatal(m.stage, *m.components())
			}
			if i == 4 {
				if m.stage != StageHelpFormat {
					t.Fatal(m.stage)
				}
				key(tea.KeyEnter)
			}
			if i == 0 {
				if m.stage != StageDatabase {
					t.Fatal(m.stage)
				}
				key(tea.KeyEnter)
			}
			if want.WebUI {
				if m.stage != StageStarterKit {
					t.Fatal(m.stage)
				}
				key(tea.KeyEnter)
			}
			if i == 4 {
				if m.stage != StageExtras {
					t.Fatal(m.stage)
				}
				key(tea.KeyEnter)
			}
			if m.stage != StageAtlasSupport {
				t.Fatal(m.stage)
			}
			key(tea.KeyEnter)
			m.pathInput.SetValue(filepath.Join(t.TempDir(), "orbit"))
			key(tea.KeyEnter)
			if m.stage != StageConfirm || project.ProjectComponents(&m.config) != want {
				t.Fatal(m.stage, m.errorMsg, project.ProjectComponents(&m.config))
			}
			key('e')
			if m.stage != StageSelectComponents || m.selectedComponentConfig() != want {
				t.Fatal(m.stage)
			}
		})
	}
}

// TestPresetDraft ensures backing out of edits preserves a custom draft and leaves preset defaults intact.
func TestPresetDraft(t *testing.T) {
	m := initialModel()
	key := func(code rune) { next, _ := m.Update(tea.KeyPressMsg{Code: code}); m = next.(model) }
	m.stage = StagePreset
	key(tea.KeyEnter)
	key(tea.KeyLeft)
	if m.stage != StagePreset {
		t.Fatal(m.stage)
	}
	key(tea.KeyDown)
	key(tea.KeyDown)
	key(tea.KeySpace)
	if m.stage != StageSelectComponents || m.selectedComponentConfig() != wizardPresets[2].components {
		t.Fatal(m.stage)
	}
	key(tea.KeySpace)
	key(tea.KeySpace)
	key(tea.KeyLeft)
	key(tea.KeyLeft)
	if m.stage != StagePreset || m.preset.index != 4 {
		t.Fatal(m.stage, m.preset)
	}
	key(tea.KeyEnter)
	if c := m.selectedComponentConfig(); c.WebAPI || !c.DatabaseSQLite {
		t.Fatal(c)
	}
	key(tea.KeyEnter)
	key(tea.KeyLeft)
	if m.stage != StageSelectComponents {
		t.Fatal(m.stage)
	}
	key(tea.KeyLeft)
	key(tea.KeyUp)
	key(tea.KeyEnter)
	if *m.components() != (project.Components{CLI: true}) {
		t.Fatal(*m.components())
	}
}

// TestPresetBackNavigation keeps unvisited customization screens out of the direct route.
func TestPresetBackNavigation(t *testing.T) {
	m := initialModel()
	key := func(code rune) { next, _ := m.Update(tea.KeyPressMsg{Code: code}); m = next.(model) }
	m.stage = StagePreset
	key(tea.KeyEnter)
	key(tea.KeyEnter)
	key(tea.KeyEnter)
	key(tea.KeyLeft)
	if m.stage != StageStarterKit {
		t.Fatal(m.stage)
	}
	key(tea.KeyLeft)
	if m.stage != StageDatabase {
		t.Fatal(m.stage)
	}
	key(tea.KeyLeft)
	if m.stage != StagePreset {
		t.Fatal(m.stage)
	}
	key('d')
	if m.stage != StageExtras || m.extrasIndex != 1 {
		t.Fatal(m.stage)
	}
	key(tea.KeyUp)
	key(tea.KeyEnter)
	if m.stage != StagePreset {
		t.Fatal(m.stage)
	}
	key('d')
	key(tea.KeyDown)
	key(tea.KeyEnter)
	if m.stage != StageAtlasSupport || m.config.Render.Example != "gopher_eats" {
		t.Fatal(m.stage)
	}
	key(tea.KeyLeft)
	if m.stage != StageExtras {
		t.Fatal(m.stage)
	}
	key(tea.KeyLeft)
	key(tea.KeyDown)
	key(tea.KeyDown)
	key(tea.KeyEnter)
	if m.stage != StageAtlasSupport || m.config.Render.Example != "" || m.config.Render.Components != wizardPresets[2].components || len(m.config.Apps) != 0 {
		t.Fatal(m.stage, m.config.Apps)
	}
	key(tea.KeyLeft)
	if m.stage != StagePreset {
		t.Fatal(m.stage)
	}
	key(tea.KeyLeft)
	if m.stage != StageModuleName {
		t.Fatal(m.stage)
	}
}

// TestFullStackDatabase keeps a single primary engine across the direct route, review and component editor.
func TestFullStackDatabase(t *testing.T) {
	for i, engine := range primaryDatabases {
		t.Run(componentLabel(engine), func(t *testing.T) {
			m := initialModel()
			m.stage = StagePreset
			m.termWidth = 80
			key := func(code rune) { next, _ := m.Update(tea.KeyPressMsg{Code: code}); m = next.(model) }
			key(tea.KeyEnter)
			key(tea.KeyUp)
			for range i {
				key(tea.KeyDown)
			}
			const hint = "You can switch later or use all three together."
			picker := ansi.Strip(m.View().Content)
			if !strings.Contains(picker, "● "+componentLabel(engine)) || !strings.Contains(picker, hint) {
				t.Fatal(picker)
			}
			key(tea.KeyEnter)
			if strings.Contains(ansi.Strip(m.View().Content), hint) {
				t.Fatal("database hint remained after selection")
			}
			key(tea.KeyLeft)
			key(tea.KeyLeft)
			key(tea.KeyEnter)
			key(tea.KeyEnter)
			selectStarterKitRow(t, &m, project.StarterKitVue)
			key(tea.KeyEnter)
			for _, k := range primaryDatabases {
				if m.components().Enabled(k) != (k == engine) {
					t.Fatal(m.components())
				}
			}
			m.stage = StageConfirm
			m.pathInput.SetValue("/tmp/orbit")
			view := ansi.Strip(m.View().Content)
			for _, want := range []string{componentLabel(engine), "Vue · Component library on · Auth on", "Create project in /tmp/orbit?", "d details"} {
				if strings.Count(view, want) != 1 {
					t.Fatal(view)
				}
			}
			if strings.Contains(view, "Development tools") || strings.Contains(view, "components included") {
				t.Fatal(view)
			}
			key('d')
			if full := ansi.Strip(m.View().Content); !strings.Contains(full, "19 components included") || !strings.Contains(full, componentLabel(engine)) {
				t.Fatal(full)
			}
			key('e')
			if m.selectedDatabaseComponentKey() != engine {
				t.Fatal(m.selectedDatabaseComponentKey())
			}
			key(tea.KeyLeft)
			if m.preset.index != fullStackPreset {
				t.Fatal(m.preset)
			}
		})
	}
}
