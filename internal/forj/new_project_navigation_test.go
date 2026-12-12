package forj

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"goforj.dev/project"
)

// TestWizardTextEditing keeps arrow keys and bracketed paste local to the active input.
func TestWizardTextEditing(t *testing.T) {
	m := initialModel()
	update := func(msg tea.Msg) { next, _ := m.Update(msg); m = next.(model) }
	update(tea.PasteMsg{Content: "Orbit"})
	update(tea.KeyPressMsg{Code: tea.KeyEnter})
	update(tea.PasteMsg{Content: "example.com/orbi"})
	update(tea.KeyPressMsg{Code: tea.KeyLeft})
	if m.stage != StageModuleName || m.moduleInput.Value() != "example.com/orbi" {
		t.Fatal("module editing lost focus")
	}
	update(tea.KeyPressMsg{Code: tea.KeyRight})
	update(tea.PasteMsg{Content: "t"})
	if m.moduleInput.Value() != "example.com/orbit" {
		t.Fatal("paste did not reach module input")
	}
	update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	if m.stage != StageProjectName || m.projectInput.Value() != "Orbit" {
		t.Fatal("back lost name")
	}
	m.stage = StageProjectPath
	m.pathInput.Focus()
	update(tea.PasteMsg{Content: "./orbit"})
	update(tea.KeyPressMsg{Code: tea.KeyLeft})
	if m.stage != StageProjectPath || m.pathInput.Value() != "./orbit" {
		t.Fatal("path editing lost focus")
	}
}

// TestWizardSelectionsStayVisible checks every focus position at laptop terminal sizes.
func TestWizardSelectionsStayVisible(t *testing.T) {
	for _, width := range []int{60, 80, 100} {
		m := initialModel()
		next, _ := m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		m = next.(model)
		m.stage = StageSelectComponents
		m.projectInput.SetValue("Orbit")
		m.moduleInput.SetValue("example.com/orbit")
		for i, item := range m.componentList.Items() {
			m.componentList.Select(i)
			v := m.View().Content
			if lipgloss.Width(v) > width || lipgloss.Height(v) > 24 || !strings.Contains(ansi.Strip(v), item.(ListItem).Name) {
				t.Fatalf("focus %d at %d columns:\n%s", i, width, ansi.Strip(v))
			}
		}
	}
}

// TestWizardGroups keeps the grouped view in sync with the selectable catalog.
func TestWizardGroups(t *testing.T) {
	m := initialModel()
	seen := map[string]int{}
	for i, g := range componentGroups {
		for j, key := range g.keys {
			seen[string(key)]++
			for _, width := range []int{60, 80, 100} {
				next, _ := m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
				m = next.(model)
				m.stage = StageSelectComponents
				m.picker = componentPicker{grouped: true, expanded: true, group: i, option: j}
				v := m.View().Content
				if lipgloss.Width(v) > width || lipgloss.Height(v) > 24 || !strings.Contains(ansi.Strip(v), componentLabel(key)) {
					t.Fatalf("%v at %d: %s", key, width, ansi.Strip(v))
				}
			}
		}
	}
	if len(seen) != len(m.componentList.Items()) {
		t.Fatal(seen)
	}
	for _, item := range m.componentList.Items() {
		if seen[string(item.(ListItem).Key)] != 1 {
			t.Fatal(item)
		}
	}
}

// TestWizardGroupChanges verifies that the same dependency rules apply in both views.
func TestWizardGroupChanges(t *testing.T) {
	m := initialModel()
	key := func(code rune) { next, _ := m.Update(tea.KeyPressMsg{Code: code}); m = next.(model) }
	m.projectInput.SetValue("Orbit")
	key(tea.KeyEnter)
	m.moduleInput.SetValue("example.com/orbit")
	key(tea.KeyEnter)
	key(tea.KeySpace)
	if !m.picker.grouped {
		t.Fatal(m.stage)
	}
	key(tea.KeyDown)
	key(tea.KeySpace)
	key(tea.KeySpace)
	if m.errorMsg == "" || !m.selectedComponentConfig().DatabaseMySQL {
		t.Fatal("Auth needs a database")
	}
	key(tea.KeyDown)
	key(tea.KeySpace)
	if c := m.selectedComponentConfig(); !c.DatabasePostgres || c.DatabaseMySQL {
		t.Fatal(c)
	}
	key(tea.KeyTab)
	if m.picker.grouped || !m.componentList.SelectedItem().(ListItem).Selected {
		t.Fatal("flat selection")
	}
	key(tea.KeyTab)
	if !m.picker.grouped || m.picker.group != 1 || m.picker.expanded {
		t.Fatal(m.picker)
	}
	key('c')
	if c := m.selectedComponentConfig(); !c.CLI || c.WebAPI {
		t.Fatal(c)
	}
	key('a')
	if !m.selectedComponentConfig().WebAPI {
		t.Fatal("all")
	}
	key(tea.KeyEnter)
	m.stage = StageConfirm
	if strings.Contains(m.View().Content, "Scheduler") {
		t.Fatal("review expanded")
	}
	key('d')
	if !strings.Contains(m.View().Content, "Scheduler") {
		t.Fatal("review missing details")
	}
	key('e')
	if m.stage != StageSelectComponents || !m.picker.grouped {
		t.Fatal(m.stage)
	}
}

// TestWizardListKeys keeps hidden list commands from filtering choices or quitting before confirmation.
func TestWizardListKeys(t *testing.T) {
	for _, stage := range []WizardStage{StageSelectComponents, StageHelpFormat, StageStarterKit, StageAtlasSupport, StageAtlasAgents, StageAtlasSurfaces} {
		for _, key := range []rune{'/', 'q'} {
			m := initialModel()
			m.stage = stage
			next, cmd := m.Update(tea.KeyPressMsg{Code: key, Text: string(key)})
			if cmd != nil || next.(model).stage != stage {
				t.Errorf("stage %d accepted hidden command %q", stage, key)
			}
		}
	}
}

// TestWizardRenamedDestination distinguishes a suggested path from one chosen by the developer.
func TestWizardRenamedDestination(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("marker", nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, custom := range []bool{false, true} {
		m := initialModel()
		enter := func() { next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}); m = next.(model) }
		m.projectInput.SetValue("Original")
		enter()
		m.stage = StageAtlasSupport
		enter()
		if filepath.Base(m.pathInput.Value()) != "original" {
			t.Fatal(m.pathInput.Value())
		}
		want := "renamed"
		if custom {
			want = "my-directory"
			m.pathInput.SetValue(want)
		}
		m.stage = StageProjectName
		m.projectInput.SetValue("Renamed")
		enter()
		m.stage = StageAtlasSupport
		enter()
		if got := filepath.Base(m.pathInput.Value()); got != want {
			t.Errorf("destination = %q, want %q", got, want)
		}
	}
}

// TestWizardLeavingDemo restores the starter and checklist when the demo is disabled or edited.
func TestWizardLeavingDemo(t *testing.T) {
	for _, demo := range []int{1, 2} {
		m := initialModel()
		key := func(code rune) { next, _ := m.Update(tea.KeyPressMsg{Code: code}); m = next.(model) }
		m.preset.index = 1
		m.choosePreset(customizeRoute)
		key(tea.KeyEnter)
		key(tea.KeyEnter)
		selectStarterKitRow(t, &m, project.StarterKitReact)
		key(tea.KeyEnter)
		m.extrasIndex = demo
		key(tea.KeyEnter)
		key(tea.KeyLeft)
		m.extrasIndex = 0
		key(tea.KeyEnter)
		if m.config.Render.StarterKit != project.StarterKitReact || *m.components() != wizardPresets[1].components || len(m.config.Apps) != 0 {
			t.Errorf("demo %d leaked into project: %v %v", demo, m.config.Render.StarterKit, *m.components())
		}
		m.stage = StageExtras
		m.extrasIndex = demo
		key(tea.KeyEnter)
		m.stage = StageConfirm
		key('e')
		if m.selectedComponentConfig() != wizardPresets[1].components || m.demoAppEnabled || m.config.Render.Example != "" || len(m.config.Apps) != 0 {
			t.Errorf("demo %d leaked into editor", demo)
		}
	}
}
