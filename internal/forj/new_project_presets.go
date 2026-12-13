package forj

import (
	"fmt"
	"strings"

	"goforj.dev/project"
)

type wizardPreset struct {
	label, description string
	components         project.Components
}

const fullStackPreset = 0

var wizardPresets = []wizardPreset{
	{"Full Stack", "All components, choose database", project.DefaultSelectedComponents()},
	{"Web App", "Frontend, API, auth and SQLite", project.Components{CLI: true, WebAPI: true, WebUI: true, Auth: true, DatabaseSQLite: true}.WithResolvedDependencies()},
	{"API", "HTTP API with SQLite", project.Components{CLI: true, WebAPI: true, DatabaseSQLite: true}},
	{"CLI", "Command-line application", project.Components{CLI: true}},
	{"Custom", "Choose individual components", project.Components{CLI: true}},
}

type presetRoute int

const (
	customizeRoute presetRoute = iota
	directRoute
	demoRoute
)

type presetSelection struct {
	database int
	index    int
	route    presetRoute
	draft    project.Components
}

// presetRows counts the same catalog entries the editor exposes, including dependencies.
func (m model) presetRows() string {
	var rows []string
	for i, p := range wizardPresets {
		cursor, style := "  ○ ", normalStyle
		if i == m.preset.index {
			cursor, style = "  ● ", listFocusedNameStyle
		}
		count := 0
		for _, g := range componentGroups {
			count += len(g.enabledNames(p.components))
		}
		badge := fmt.Sprintf("%2d", count)
		if m.termWidth >= 70 {
			badge += " component"
			if count != 1 {
				badge += "s"
			}
		}
		if i == len(wizardPresets)-1 {
			badge = "  "
			if m.preset.draft.CLI {
				p.description = "Resume your component choices"
			}
		}
		rows = append(rows, style.Render(cursor+fmt.Sprintf("%-12s", p.label))+helpStyle.Render(fmt.Sprintf("%-31s %s", p.description, badge)))
	}
	return strings.Join(rows, "\n")
}

// choosePreset shares the editor's commit path so starter kit eligibility follows Web UI.
func (m *model) choosePreset(route presetRoute) {
	c := m.preset.components()
	if m.preset.index == len(wizardPresets)-1 && route != demoRoute {
		route = customizeRoute
	}
	for i, row := range m.componentList.Items() {
		item := row.(ListItem)
		item.Selected = c.Enabled(item.Key)
		m.componentList.SetItem(i, item)
	}
	m.picker = componentPicker{grouped: true}
	m.preset.route = route
	m.extrasIndex = 0
	m.applyExtrasSelection()
	m.config.Render.StarterKit = project.StarterKitNone
	m.config.Render.StarterKitOptions = nil
	m.errorMsg = ""
	if route == customizeRoute {
		m.stage = StageSelectComponents
		return
	}
	m.applyComponentSelection()
	m.applyHelpFormatSelection()
	m.stage = StageAtlasSupport
	if route == demoRoute {
		m.extrasIndex = 1
		m.stage = StageExtras
	} else if m.preset.index == fullStackPreset {
		m.stage = StageDatabase
	} else if m.starterKitApplicable {
		m.stage = StageStarterKit
	}
}

// rememberCustomSelection preserves edits across Back without changing the built-in presets.
func (m *model) rememberCustomSelection() {
	c := m.selectedComponentConfig()
	if c != m.preset.components() || m.preset.index == len(wizardPresets)-1 {
		m.preset.index = len(wizardPresets) - 1
		m.preset.draft = c
	}
}

// databaseRows uses the editor's engine order so Full Stack offers the same choices.
func (m model) databaseRows() string {
	var rows []string
	for i, key := range primaryDatabases {
		if i == m.preset.database {
			rows = append(rows, listFocusedNameStyle.Render("  ● "+componentLabel(key)))
		} else {
			rows = append(rows, normalStyle.Render("  ○ "+componentLabel(key)))
		}
	}
	rows = append(rows, "", helpStyle.Render("  You can switch later or use all three together."))
	return strings.Join(rows, "\n")
}

// components applies local choices to a copy so changes never alter the preset catalog.
func (p presetSelection) components() project.Components {
	if p.index == len(wizardPresets)-1 && p.draft.CLI {
		return p.draft
	}
	c := wizardPresets[p.index].components
	if p.index == fullStackPreset {
		for i, key := range primaryDatabases {
			c.SetEnabled(key, i == p.database)
		}
	}
	return c
}
