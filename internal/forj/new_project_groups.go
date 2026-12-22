package forj

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"goforj.dev/project"
)

type componentGroup struct {
	label string
	keys  []project.ComponentKey
}

var primaryDatabases = []project.ComponentKey{project.ComponentDatabaseMySQL, project.ComponentDatabasePostgres, project.ComponentDatabaseSQLite}

// Grouping changes how the wizard presents the catalog. The existing checklist
// still owns selections, exclusive database choices and dependency resolution.
var componentGroups = []componentGroup{
	{"Application", []project.ComponentKey{project.ComponentWebAPI, project.ComponentWebUI, project.ComponentCLI}},
	{"Database", primaryDatabases},
	{"Access & mail", []project.ComponentKey{project.ComponentAuth, project.ComponentOAuth, project.ComponentAuthorization, project.ComponentRBAC, project.ComponentMail, project.ComponentNotification}},
	{"Data & features", []project.ComponentKey{project.ComponentCache, project.ComponentStorage, project.ComponentSearch, project.ComponentFeature}},
	{"Background work", []project.ComponentKey{project.ComponentJobs, project.ComponentScheduler, project.ComponentEvents}},
	{"Development", []project.ComponentKey{project.ComponentDocker, project.ComponentMetrics, project.ComponentObservability, project.ComponentGrafana}},
}

type componentPicker struct {
	grouped  bool
	group    int
	expanded bool
	option   int
	details  bool
}

// componentLabel avoids repeating the database group name on each driver.
func componentLabel(key project.ComponentKey) string {
	def, _ := project.ComponentDefinitionByKey(key)
	if project.IsAppDatabaseComponent(key) {
		return strings.TrimSuffix(strings.TrimPrefix(def.Label, "Database ("), ")")
	}
	return def.Label
}

// enabledNames uses the effective project configuration at review, including demo Apps.
func (g componentGroup) enabledNames(c project.Components) []string {
	var names []string
	for _, key := range g.keys {
		if c.Enabled(key) {
			names = append(names, componentLabel(key))
		}
	}
	return names
}

// focusOption keeps the two views on the same underlying checklist item.
func (m *model) focusOption() {
	key := componentGroups[m.picker.group].keys[m.picker.option]
	for i, item := range m.componentList.Items() {
		if item.(ListItem).Key == key {
			m.componentList.Select(i)
			return
		}
	}
}

// groupKey handles navigation only. Component changes use the existing Space handler.
func (m *model) groupKey(key string) bool {
	p := &m.picker
	if key == "tab" {
		m.errorMsg = ""
		if p.grouped {
			m.focusOption()
		} else {
			current := m.componentList.SelectedItem().(ListItem).Key
			for i, g := range componentGroups {
				for j, k := range g.keys {
					if k == current {
						p.group = i
						p.option = j
					}
				}
			}
			p.expanded = false
		}
		p.grouped = !p.grouped
		return true
	}
	if !p.grouped {
		return false
	}
	g := componentGroups[p.group]
	switch key {
	case "up", "k", "down", "j":
		step := 1
		if key == "up" || key == "k" {
			step = -1
		}
		if p.expanded {
			p.option = min(len(g.keys)-1, max(0, p.option+step))
		} else {
			p.group = min(len(componentGroups)-1, max(0, p.group+step))
			p.option = 0
		}
	case "right", "space":
		if p.expanded && key == "space" {
			m.focusOption()
			if g.keys[p.option] == project.ComponentCLI {
				m.errorMsg = ""
				return true
			}
			return false
		}
		p.expanded = true
	case "left":
		if !p.expanded {
			return false
		}
		p.expanded = false
	case "enter":
		if !p.expanded {
			return false
		}
		p.expanded = false
	default:
		return false
	}
	m.errorMsg = ""
	return true
}

// componentHint calls out the constraints that affect other choices.
func componentHint(key project.ComponentKey) string {
	switch key {
	case project.ComponentCLI:
		return "CLI is included in every project."
	case project.ComponentAuth:
		return "Auth needs Web API, mail, cache and a database."
	case project.ComponentOAuth:
		return "OAuth also enables Auth and its requirements."
	case project.ComponentGrafana:
		return "Grafana enables observability, Docker, metrics and Web API."
	case project.ComponentObservability:
		return "Collect metrics locally with Docker and Web API."
	case project.ComponentMetrics:
		return "Metrics requires Web API."
	}
	if project.IsAppDatabaseComponent(key) {
		return "Choose one engine. Auth requires a database."
	}
	def, _ := project.ComponentDefinitionByKey(key)
	return def.Description
}

// groupRows shows a summary until the developer opens a category.
func (m model) groupRows() string {
	c := m.selectedComponentConfig()
	var rows []string
	p := m.picker
	for i, g := range componentGroups {
		active := p.group == i
		indicator := "  ▸ "
		style := normalStyle
		if active {
			style = listFocusedNameStyle
			indicator = "› ▸ "
		}
		if active && p.expanded {
			indicator = "  ▾ "
		}
		names := g.enabledNames(c)
		summary := "Off"
		if len(names) > 0 {
			summary = strings.Join(names[:min(2, len(names))], ", ")
		}
		if len(names) > 2 {
			summary += fmt.Sprintf(" +%d", len(names)-2)
		}
		if g.label == "Application" {
			summary = strings.Join(names, ", ")
		}
		rows = append(rows, style.Render(indicator+fmt.Sprintf("%-17s", g.label))+helpStyle.Render(summary))
		if !active || !p.expanded {
			continue
		}
		for j, k := range g.keys {
			cursor := "  "
			dot := "○"
			label := componentLabel(k)
			itemStyle := helpStyle
			if c.Enabled(k) {
				dot = "●"
				itemStyle = normalStyle
			}
			if k == project.ComponentCLI {
				label += "  (required)"
			}
			if j == p.option {
				cursor = "› "
				itemStyle = listFocusedNameStyle
			}
			rows = append(rows, "    "+itemStyle.Render(cursor+dot+" "+label))
		}
	}
	if m.errorMsg == "" {
		var labels []string
		for _, key := range componentGroups[p.group].keys {
			labels = append(labels, componentLabel(key))
		}
		hint := "Edit " + strings.Join(labels, " · ")
		if m.extrasIndex == 2 {
			hint = "Gopher Eats overrides these choices while selected."
		}
		if m.extrasIndex == 1 {
			hint = "Uptime Gopher adds required features and uses MySQL."
		}
		if p.expanded {
			hint = componentHint(componentGroups[p.group].keys[p.option])
		}
		rows = append(rows, "", helpStyle.Width(max(16, m.termWidth-6)).Render("  "+hint))
	}
	return strings.Join(rows, "\n")
}

// componentCommands makes both views discoverable without a separate settings screen.
func (m model) componentCommands() []string {
	if !m.picker.grouped {
		return []string{"↑↓ move", "Space toggle", "Tab groups", "a all", "c clear", "Enter next", "Shift+Tab back", "Esc cancel"}
	}
	options := fmt.Sprintf("Tab all %d options", len(m.componentList.Items()))
	if m.picker.expanded {
		return []string{"↑↓ move", "Space toggle", "Enter done", options, "Esc cancel"}
	}
	return []string{"↑↓ move", "Space edit", options, "Enter next", "Shift+Tab back", "Esc cancel"}
}

// reviewComponents keeps a short default review and provides the complete breakdown on demand.
func (m model) reviewComponents(c project.Components) string {
	var lines []string
	for _, g := range componentGroups {
		names := g.enabledNames(c)
		if len(names) == 0 {
			continue
		}
		label := fmt.Sprintf("%-17s", g.label)
		value := strings.Join(names, ", ")
		width := m.termWidth
		if width == 0 {
			width = wizardWidth
		}
		value = lipgloss.NewStyle().Width(max(16, width-26)).Render(value)
		lines = append(lines, lipgloss.JoinHorizontal(lipgloss.Top, helpStyle.Render("  "+label), normalStyle.Render(value)))
	}
	return strings.Join(lines, "\n")
}
