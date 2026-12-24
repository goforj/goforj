package forj

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"goforj.dev/cli/help"
	"goforj.dev/command"
	"goforj.dev/console"
	"goforj.dev/internal/atlas/agents"
	"goforj.dev/internal/atlas/install"
	"goforj.dev/internal/clioutput"
	"goforj.dev/internal/generate"
	"goforj.dev/internal/logger"
	"goforj.dev/internal/projectlayout"
	"goforj.dev/project"
	"goforj.dev/version"
	"gopkg.in/yaml.v3"
)

// WizardStage identifies the current step in the project creation wizard.
type WizardStage int

const (
	// StageProjectName collects the display name for the generated project.
	StageProjectName WizardStage = iota
	// StageModuleName collects the Go module path.
	StageModuleName
	// StagePreset offers starting points before optional component editing.
	StagePreset
	// StageSelectComponents collects the project-level component selection.
	StageSelectComponents
	// StageDatabase lets Full Stack users pick an engine without opening the editor.
	StageDatabase
	// StageHelpFormat collects the CLI help formatter.
	StageHelpFormat
	// StageStarterKit collects the frontend starter kit when Web UI is enabled.
	StageStarterKit
	// StageExtras collects optional project profiles that expand component selection.
	StageExtras
	// StageAtlasSupport collects optional AI agent support installation.
	StageAtlasSupport
	// StageAtlasAgents collects custom AI agent selections.
	StageAtlasAgents
	// StageAtlasSurfaces collects custom Atlas file surface selections.
	StageAtlasSurfaces
	// StageProjectPath collects the destination directory.
	StageProjectPath
	// StageConfirm shows the final project creation summary.
	StageConfirm
	// StageDone marks the wizard as ready to quit.
	StageDone
)

var (
	primaryText          = lipgloss.Color("#f5f6f7") // off-white
	mutedText            = lipgloss.Color("#8b93a1") // gray
	accentColor          = lipgloss.Color("#FFAB78")
	errorColor           = lipgloss.Color("#c97b7b") // muted red
	normalStyle          = lipgloss.NewStyle().Foreground(primaryText)
	successStyle         = lipgloss.NewStyle().Foreground(lipgloss.Color("#83C9AE"))
	titleStyle           = lipgloss.NewStyle().Foreground(primaryText).Bold(true)
	helpStyle            = lipgloss.NewStyle().Foreground(mutedText)
	progressCurrentStyle = lipgloss.NewStyle().Foreground(accentColor).Bold(true)
	titleIndicatorStyle  = lipgloss.NewStyle().Foreground(mutedText)
	errorStyle           = lipgloss.NewStyle().Foreground(errorColor)
	labelKeyStyle        = lipgloss.NewStyle().Foreground(lipgloss.Color("15")).Bold(true)
	labelSepStyle        = lipgloss.NewStyle().Foreground(mutedText)
	listNameStyle        = lipgloss.NewStyle().Foreground(primaryText)
	listDescStyle        = lipgloss.NewStyle().Foreground(mutedText)
	listFocusedNameStyle = lipgloss.NewStyle().Foreground(accentColor).Bold(true)
	listFocusedDescStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#b8c0d0"))
	listOptionMutedStyle = lipgloss.NewStyle().Foreground(mutedText)
	statusErrorStyle     = lipgloss.NewStyle().Foreground(errorColor)
)

// ListItem adapts a project component definition to the Bubbles list model.
type ListItem struct {
	Key      project.ComponentKey
	Name     string
	Desc     string
	Selected bool
}

// Title satisfies the Bubbles list item contract for project component rows.
func (i ListItem) Title() string { return i.Name }

// Description satisfies the Bubbles list item contract for project component rows.
func (i ListItem) Description() string { return i.Desc }

// FilterValue satisfies the Bubbles list item contract even though filtering is disabled.
func (i ListItem) FilterValue() string { return i.Name }

// StarterKitItem adapts a starter-kit definition to the Bubbles list model.
type StarterKitItem struct {
	Key   project.StarterKit
	Label string
	Desc  string
}

// Title satisfies the Bubbles list item contract for starter-kit rows.
func (i StarterKitItem) Title() string { return i.Label }

// Description satisfies the Bubbles list item contract for starter-kit rows.
func (i StarterKitItem) Description() string { return i.Desc }

// FilterValue satisfies the Bubbles list item contract even though filtering is disabled.
func (i StarterKitItem) FilterValue() string { return i.Label }

// HelpFormatItem adapts a help formatter option to the Bubbles list model.
type HelpFormatItem struct {
	Key   project.HelpFormat
	Label string
	Desc  string
}

// Title satisfies the Bubbles list item contract for help-format rows.
func (i HelpFormatItem) Title() string { return i.Label }

// Description satisfies the Bubbles list item contract for help-format rows.
func (i HelpFormatItem) Description() string { return i.Desc }

// FilterValue satisfies the Bubbles list item contract even though filtering is disabled.
func (i HelpFormatItem) FilterValue() string { return i.Label }

type starterKitOptionRow struct {
	Label   string
	Enabled bool
}

type atlasMode string

const (
	atlasModeRecommended atlasMode = "recommended"
	atlasModeMinimal     atlasMode = "minimal"
	atlasModeCustom      atlasMode = "custom"
	atlasModeSkip        atlasMode = "skip"
)

type atlasSurface string

const (
	atlasSurfaceGuidelines atlasSurface = "guidelines"
	atlasSurfaceSkills     atlasSurface = "skills"
	atlasSurfaceMCP        atlasSurface = "mcp"
)

// AtlasModeItem adapts an Atlas support mode to the Bubbles list model.
type AtlasModeItem struct {
	Mode  atlasMode
	Label string
	Desc  string
}

// Title satisfies the Bubbles list item contract for Atlas mode rows.
func (i AtlasModeItem) Title() string { return i.Label }

// Description satisfies the Bubbles list item contract even though descriptions are manually rendered.
func (i AtlasModeItem) Description() string { return i.Desc }

// FilterValue satisfies the Bubbles list item contract even though filtering is disabled.
func (i AtlasModeItem) FilterValue() string { return i.Label }

// AtlasAgentItem adapts a supported local AI agent to the Bubbles list model.
type AtlasAgentItem struct {
	Name        string
	DisplayName string
	Detected    bool
	Selected    bool
}

// Title satisfies the Bubbles list item contract for Atlas agent rows.
func (i AtlasAgentItem) Title() string { return i.DisplayName }

// Description satisfies the Bubbles list item contract even though descriptions are manually rendered.
func (i AtlasAgentItem) Description() string {
	if i.Detected {
		return "detected"
	}
	return "available"
}

// FilterValue satisfies the Bubbles list item contract even though filtering is disabled.
func (i AtlasAgentItem) FilterValue() string { return i.DisplayName }

// AtlasSurfaceItem adapts an Atlas install surface to the Bubbles list model.
type AtlasSurfaceItem struct {
	Surface  atlasSurface
	Label    string
	Desc     string
	Selected bool
}

// Title satisfies the Bubbles list item contract for Atlas surface rows.
func (i AtlasSurfaceItem) Title() string { return i.Label }

// Description satisfies the Bubbles list item contract even though descriptions are manually rendered.
func (i AtlasSurfaceItem) Description() string { return i.Desc }

// FilterValue satisfies the Bubbles list item contract even though filtering is disabled.
func (i AtlasSurfaceItem) FilterValue() string { return i.Label }

// makeProjectComponentItems converts the shared component catalog into wizard rows.
func makeProjectComponentItems() []list.Item {
	definitions := project.ProjectWizardComponentDefinitions()
	items := make([]list.Item, 0, len(definitions))
	for _, component := range definitions {
		items = append(items, ListItem{
			Key:      component.Key,
			Name:     component.Label,
			Desc:     component.Description,
			Selected: component.DefaultSelected,
		})
	}
	return items
}

// makeStarterKitItems converts the shared starter-kit catalog into wizard rows.
func makeStarterKitItems() []list.Item {
	definitions := project.StarterKitCatalog()
	items := make([]list.Item, 0, len(definitions))
	for _, definition := range definitions {
		items = append(items, StarterKitItem{
			Key:   definition.Key,
			Label: definition.Label,
			Desc:  definition.Description,
		})
	}
	return items
}

// makeHelpFormatItems converts the shared help formatter catalog into wizard rows.
func makeHelpFormatItems() []list.Item {
	definitions := project.HelpFormatCatalog()
	items := make([]list.Item, 0, len(definitions))
	for _, definition := range definitions {
		items = append(items, HelpFormatItem{
			Key:   definition.Key,
			Label: definition.Label,
			Desc:  definition.Description,
		})
	}
	return items
}

// makeAtlasModeItems returns the high-level Atlas install choices for the wizard.
func makeAtlasModeItems() []list.Item {
	return []list.Item{
		AtlasModeItem{Mode: atlasModeRecommended, Label: "Recommended", Desc: "guidelines, skills and MCP"},
		AtlasModeItem{Mode: atlasModeMinimal, Label: "Minimal", Desc: "guidelines only"},
		AtlasModeItem{Mode: atlasModeCustom, Label: "Custom", Desc: "choose agents and install surfaces"},
		AtlasModeItem{Mode: atlasModeSkip, Label: "Skip", Desc: "do not install local agent support"},
	}
}

// atlasAgentChoices keeps the wizard's detected recommendations stable through final installation.
type atlasAgentChoices struct {
	items       []list.Item
	recommended []string
}

// makeAtlasAgentChoices captures wizard rows and recommendations before project creation changes filesystem context.
func makeAtlasAgentChoices() atlasAgentChoices {
	options := agents.AgentOptions(context.Background())
	recommendedNames := agents.RecommendedAgents(options)
	recommended := map[string]bool{}
	for _, name := range recommendedNames {
		recommended[name] = true
	}
	items := make([]list.Item, 0, len(options))
	for _, option := range options {
		items = append(items, AtlasAgentItem{
			Name:        option.Name,
			DisplayName: option.DisplayName,
			Detected:    option.Detected,
			Selected:    recommended[option.Name],
		})
	}
	return atlasAgentChoices{items: items, recommended: recommendedNames}
}

// makeAtlasSurfaceItems returns install surfaces with the recommended defaults selected.
func makeAtlasSurfaceItems() []list.Item {
	return []list.Item{
		AtlasSurfaceItem{Surface: atlasSurfaceGuidelines, Label: "Guidelines", Desc: "project guidance for local agents", Selected: true},
		AtlasSurfaceItem{Surface: atlasSurfaceSkills, Label: "Skills / prompts", Desc: "framework-specific reusable instructions", Selected: true},
		AtlasSurfaceItem{Surface: atlasSurfaceMCP, Label: "MCP server config", Desc: "read-only project tools and docs search", Selected: true},
	}
}

type model struct {
	picker               componentPicker
	preset               presetSelection
	banner               projectBanner
	stage                WizardStage
	projectInput         textinput.Model
	moduleInput          textinput.Model
	pathInput            textinput.Model
	componentList        list.Model
	helpFormatList       list.Model
	starterKitList       list.Model
	atlasModeList        list.Model
	atlasAgentList       list.Model
	atlasSurfaceList     list.Model
	suggestedPath        string
	config               project.Config
	cancelled            bool
	errorMsg             string
	targetPath           string
	termWidth            int
	termHeight           int
	allowNonEmpty        bool
	extrasIndex          int
	demoAppEnabled       bool
	starterKitApplicable bool
	componentLibrary     bool
	disableFrontendAuth  bool
	resourcePreparation  *newProjectResourcePreparation
	noGlobal             bool
	atlasMode            atlasMode
	atlasRecommendations []string
}

const wizardWidth = 90

// newProjectModelOptions carries non-interactive command flags into wizard validation.
type newProjectModelOptions struct {
	allowNonEmpty bool
}

// components returns the one mutable capability set shared by every wizard stage.
func (m *model) components() *project.Components {
	return &m.config.Render.Components
}

// finalizeConfig derives development tasks only after the effective resource and service plans are valid.
func (m *model) finalizeConfig() error {
	preparation, err := m.selectedResourcePreparation()
	if err != nil {
		return fmt.Errorf("resolve App resources: %w", err)
	}

	m.config.UpdatedAt = time.Now().Format("2006-01-02 15:04:05 MST")
	m.config.Render.GoForjVersion = version.Semver()
	components := m.components()
	m.config.Render.StarterKit = project.NormalizeStarterKit(m.config.Render.StarterKit)
	if !components.WebUI || components.DemoApp {
		m.config.Render.StarterKit = project.StarterKitNone
		m.config.Render.StarterKitOptions = nil
	}
	m.config.Render.HelpFormat = project.NormalizeHelpFormat(m.config.Render.HelpFormat)
	m.config.Render.AgentGuidance = m.selectedAgentGuidance()
	// Reset slices before populating.
	m.config.Dev = project.DevConfig{
		Pre:               []project.DevTask{},
		Apps:              map[string]project.DevApp{},
		SoundOnWatchError: true,
		AutoMigrate:       components.HasDatabase(),
		DownOnExit:        true,
		WirePaths:         []string{project.DefaultApp().WireDir},
	}
	serviceTasks := planNewProjectServiceTasks(preparation.servicePlan, *components)
	m.config.Dev.Pre = append(m.config.Dev.Pre, serviceTasks.Pre...)
	m.config.Dev.Down = append(m.config.Dev.Down, serviceTasks.Down...)

	if components.WebUI && project.StarterKitUsesNPM(m.config.Render.StarterKit) {
		m.config.Dev.Pre = append(m.config.Dev.Pre, generatedDevFrontendInstallTask(project.DefaultApp()))
	}

	if components.HasRuntime() {
		m.config.Dev.Apps = map[string]project.DevApp{
			project.DefaultAppName: generatedDevAppConfig(&m.config, project.DefaultApp(), ""),
		}
	}

	if components.WebUI && !project.StarterKitUsesNPM(m.config.Render.StarterKit) && packageJSONHasNpmDev(m.targetPath) {
		m.config.Dev.Watches = append(m.config.Dev.Watches, project.DevWatch{
			Name:  "NPM",
			Watch: frontendNPMWatch(projectlayout.FrontendDir(".", project.DefaultApp())),
			Exec:  "npm run dev",
		})
	}
	return nil
}

// selectedAgentGuidance maps wizard surfaces onto the durable render contract independently from optional Atlas features.
func (m model) selectedAgentGuidance() project.AgentGuidance {
	if m.selectedAtlasSurfaces().guidelines {
		return project.AgentGuidanceBaseline
	}
	return project.AgentGuidanceNone
}

// frontendNPMWatch returns compatibility filters for an existing frontend whose
// build lifecycle is not owned by a known GoForj starter kit.
func frontendNPMWatch(frontendDir string) string {
	return "-cd ./" + filepath.ToSlash(frontendDir) + " -xdir _data -xdir node_modules -xdir dist"
}

// wizardChoices leaves rendering and cancellation to the wizard so hidden list commands cannot intercept input.
func wizardChoices(items []list.Item, height int) list.Model {
	delegate := list.NewDefaultDelegate()
	delegate.ShowDescription = false
	choices := list.New(items, delegate, 42, height)
	choices.SetFilteringEnabled(false)
	choices.DisableQuitKeybindings()
	choices.SetShowStatusBar(false)
	choices.SetShowPagination(false)
	choices.SetShowHelp(false)
	return choices
}

// initialModelWithOptions builds wizard state for command-line flags that need to affect validation.
func initialModelWithOptions(options newProjectModelOptions) model {
	ti := styledTextInput()
	ti.Placeholder = "My Awesome App"
	ti.Focus()
	ti.CharLimit = 64

	pi := styledTextInput()
	pi.Placeholder = "Use current dir or provide a path"

	atlasAgents := makeAtlasAgentChoices()
	components := project.DefaultSelectedComponents()
	return model{
		stage:                StageProjectName,
		projectInput:         ti,
		moduleInput:          styledTextInput(),
		pathInput:            pi,
		componentList:        wizardChoices(makeProjectComponentItems(), 12),
		helpFormatList:       wizardChoices(makeHelpFormatItems(), 2),
		starterKitList:       wizardChoices(makeStarterKitItems(), 4),
		starterKitApplicable: components.WebUI,
		componentLibrary:     true,
		atlasModeList:        wizardChoices(makeAtlasModeItems(), 4),
		atlasAgentList:       wizardChoices(atlasAgents.items, 4),
		atlasSurfaceList:     wizardChoices(makeAtlasSurfaceItems(), 3),
		atlasMode:            atlasModeRecommended,
		atlasRecommendations: append([]string(nil), atlasAgents.recommended...),
		allowNonEmpty:        options.allowNonEmpty,
		config: project.Config{
			Render: project.RenderConfig{
				GoForjVersion: version.Semver(),
				Components:    components,
				StarterKit:    project.DefaultStarterKit(),
				HelpFormat:    project.DefaultHelpFormat(),
			},
		},
	}
}

// Init satisfies tea.Model and starts cursor blinking for text inputs.
func (m model) Init() tea.Cmd {
	if m.banner.playing() {
		return tea.Batch(textinput.Blink, tea.RequestBackgroundColor, m.banner.tick())
	}
	return textinput.Blink
}

// applyComponentSelection commits wizard capabilities to their render-compatible component flags.
func (m *model) applyComponentSelection() {
	*m.components() = m.selectedComponentConfig().WithResolvedDependencies()
	m.starterKitApplicable = m.components().WebUI
	if !m.components().WebUI {
		m.config.Render.StarterKit = project.StarterKitNone
		m.config.Render.StarterKitOptions = nil
	}
}

// applyHelpFormatSelection commits the highlighted formatter before the wizard advances.
func (m *model) applyHelpFormatSelection() {
	index := m.helpFormatList.Index()
	if index < 0 || index >= len(m.helpFormatList.Items()) {
		m.config.Render.HelpFormat = project.DefaultHelpFormat()
		return
	}
	item, ok := m.helpFormatList.Items()[index].(HelpFormatItem)
	if !ok {
		m.config.Render.HelpFormat = project.DefaultHelpFormat()
		return
	}
	m.config.Render.HelpFormat = project.NormalizeHelpFormat(item.Key)
}

// applyStarterKitSelection commits the highlighted kit while honoring the Web UI capability boundary.
func (m *model) applyStarterKitSelection() {
	if !m.config.Render.Components.WebUI {
		m.config.Render.StarterKit = project.StarterKitNone
		m.config.Render.StarterKitOptions = nil
		return
	}
	index := m.starterKitList.Index()
	if index < 0 || index >= len(m.starterKitList.Items()) {
		m.config.Render.StarterKit = project.StarterKitNone
		m.config.Render.StarterKitOptions = nil
		return
	}
	item, ok := m.starterKitList.Items()[index].(StarterKitItem)
	if !ok {
		m.config.Render.StarterKit = project.StarterKitNone
		m.config.Render.StarterKitOptions = nil
		return
	}
	m.config.Render.StarterKit = project.NormalizeStarterKit(item.Key)
	m.config.Render.StarterKitOptions = project.StarterOptions(m.config.Render.StarterKit, m.componentLibrary, m.disableFrontendAuth && m.components().Auth)
}

// applyExtrasSelection applies Demo's temporary constraints without erasing the unlocked component choices.
func (m *model) applyExtrasSelection() {
	m.demoAppEnabled = m.extrasIndex == 1
	if m.config.Render.Example == "gopher_eats" && m.extrasIndex != 2 {
		delete(m.config.Apps, "kitchen")
		delete(m.config.Apps, "delivery")
	}
	m.config.Render.Example = ""
	if m.extrasIndex == 2 {
		configureGopherEats(&m.config)
		m.resetResourcePreview()
		return
	}
	selected := m.selectedComponentConfig()
	if !m.demoAppEnabled {
		selected.DemoApp = false
		selected.ResolveDependencies()
		*m.components() = selected
		m.resetResourcePreview()
		return
	}
	selected.DemoApp = true
	// Demo owns a MySQL-only compatibility contract until its generated SQL supports every database driver.
	selected.CLI = true
	selected.Auth = true
	selected.WebAPI = true
	selected.WebUI = true
	selected.Scheduler = true
	selected.Jobs = true
	selected.DatabaseMySQL = true
	selected.DatabasePostgres = false
	selected.DatabaseSQLite = false
	m.config.Render.StarterKit = project.StarterKitNone
	m.config.Render.StarterKitOptions = nil
	selected.ResolveDependencies()
	*m.components() = selected
	m.resetResourcePreview()
}

// restoreBeforeDemo keeps the highlighted demo available while editing the underlying project.
func (m *model) restoreBeforeDemo() {
	if !m.demoAppEnabled && m.config.Render.Example != "gopher_eats" {
		return
	}
	highlighted := m.extrasIndex
	m.extrasIndex = 0
	m.applyExtrasSelection()
	m.extrasIndex = highlighted
	if m.preset.route == customizeRoute {
		m.applyStarterKitSelection()
	} else {
		m.config.Render.StarterKit = project.StarterKitNone
		m.config.Render.StarterKitOptions = nil
	}
}

// resetResourcePreview invalidates owner-derived state after an earlier wizard choice changes.
func (m *model) resetResourcePreview() {
	m.resourcePreparation = nil
}

// selectedResourcePreparation returns the Path-reconciled renderer handoff or validates the ordinary defaults.
func (m model) selectedResourcePreparation() (newProjectResourcePreparation, error) {
	if m.resourcePreparation != nil {
		return cloneNewProjectResourcePreparation(*m.resourcePreparation), nil
	}
	return m.defaultResourcePreparation()
}

// defaultResourcePreparation keeps fresh wizard proposals independent of a previous target's owner configuration.
func (m model) defaultResourcePreparation() (newProjectResourcePreparation, error) {
	components := m.config.Render.Components
	if m.config.Render.Example == "gopher_eats" {
		components = project.ProjectComponents(&m.config)
	}
	plan, err := project.DefaultResourcePlan(components)
	if err != nil {
		return newProjectResourcePreparation{}, err
	}
	intent := project.LocalServiceIntent{}
	if m.config.Render.Example == "gopher_eats" {
		for _, key := range []project.ResourceKey{project.ResourceQueue, project.ResourceEvents} {
			plan = plan.WithSelection(key, project.DriverSelection{Active: "nats", Supported: []string{"nats"}})
		}
		intent = gopherEatsServiceIntent(intent)
	}
	return resolveNewProjectResourcePreparation(plan, components, intent, nil)
}

// applyAtlasModeSelection centralizes apply atlas mode selection behavior so callers follow the same contract.
func (m *model) applyAtlasModeSelection() {
	index := m.atlasModeList.Index()
	if index < 0 || index >= len(m.atlasModeList.Items()) {
		m.atlasMode = atlasModeRecommended
		return
	}
	item, ok := m.atlasModeList.Items()[index].(AtlasModeItem)
	if !ok {
		m.atlasMode = atlasModeRecommended
		return
	}
	m.atlasMode = item.Mode
}

// atlasInstallOptions centralizes atlas install options behavior so callers follow the same contract.
func (m model) atlasInstallOptions(root string) install.Options {
	surfaces := m.selectedAtlasSurfaces()
	return install.Options{
		Root:       root,
		Agents:     m.selectedAtlasAgents(),
		Guidelines: &surfaces.guidelines,
		Skills:     &surfaces.skills,
		MCP:        &surfaces.mcp,
	}
}

// atlasInstallEnabled centralizes atlas install enabled behavior so callers follow the same contract.
func (m model) atlasInstallEnabled() bool {
	return m.atlasMode != atlasModeSkip
}

// selectedAtlasAgents centralizes selected atlas agents behavior so callers follow the same contract.
func (m model) selectedAtlasAgents() []string {
	if m.atlasMode == atlasModeSkip {
		return nil
	}
	if m.atlasMode != atlasModeCustom {
		return append([]string(nil), m.atlasRecommendations...)
	}
	return m.selectedCustomAtlasAgents()
}

// selectedCustomAtlasAgents centralizes selected custom atlas agents behavior so callers follow the same contract.
func (m model) selectedCustomAtlasAgents() []string {
	names := []string{}
	for _, listItem := range m.atlasAgentList.Items() {
		item, ok := listItem.(AtlasAgentItem)
		if ok && item.Selected {
			names = append(names, item.Name)
		}
	}
	return names
}

type atlasSurfaceSelection struct {
	guidelines bool
	skills     bool
	mcp        bool
}

// any centralizes any behavior so callers follow the same contract.
func (s atlasSurfaceSelection) any() bool {
	return s.guidelines || s.skills || s.mcp
}

// selectedAtlasSurfaces centralizes selected atlas surfaces behavior so callers follow the same contract.
func (m model) selectedAtlasSurfaces() atlasSurfaceSelection {
	switch m.atlasMode {
	case atlasModeSkip:
		return atlasSurfaceSelection{}
	case atlasModeMinimal:
		return atlasSurfaceSelection{guidelines: true}
	case atlasModeRecommended:
		return atlasSurfaceSelection{guidelines: true, skills: true, mcp: true}
	}
	selection := atlasSurfaceSelection{}
	for _, listItem := range m.atlasSurfaceList.Items() {
		item, ok := listItem.(AtlasSurfaceItem)
		if !ok || !item.Selected {
			continue
		}
		switch item.Surface {
		case atlasSurfaceGuidelines:
			selection.guidelines = true
		case atlasSurfaceSkills:
			selection.skills = true
		case atlasSurfaceMCP:
			selection.mcp = true
		}
	}
	return selection
}

// toggleAtlasAgentSelection centralizes toggle atlas agent selection behavior so callers follow the same contract.
func (m *model) toggleAtlasAgentSelection() {
	index := m.atlasAgentList.Index()
	if index < 0 || index >= len(m.atlasAgentList.Items()) {
		return
	}
	item, ok := m.atlasAgentList.Items()[index].(AtlasAgentItem)
	if !ok {
		return
	}
	item.Selected = !item.Selected
	m.atlasAgentList.SetItem(index, item)
}

// toggleAtlasSurfaceSelection centralizes toggle atlas surface selection behavior so callers follow the same contract.
func (m *model) toggleAtlasSurfaceSelection() {
	index := m.atlasSurfaceList.Index()
	if index < 0 || index >= len(m.atlasSurfaceList.Items()) {
		return
	}
	item, ok := m.atlasSurfaceList.Items()[index].(AtlasSurfaceItem)
	if !ok {
		return
	}
	item.Selected = !item.Selected
	m.atlasSurfaceList.SetItem(index, item)
}

// Update advances the project wizard state in response to terminal input.
func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case bannerTick:
		if m.banner.playing() {
			m.banner.frame++
			return m, m.banner.tick()
		}
		return m, nil
	case tea.BackgroundColorMsg:
		m.banner.light = !msg.IsDark()
		return m, nil
	case tea.WindowSizeMsg:
		m.banner.resize(msg.Width, msg.Height)
		m.termHeight = msg.Height
		if msg.Width > 0 && msg.Width < wizardWidth {
			m.termWidth = msg.Width
		} else {
			m.termWidth = wizardWidth
		}
		return m, nil
	case tea.PasteMsg:
		switch m.stage {
		case StageProjectName:
			m.projectInput, _ = m.projectInput.Update(msg)
		case StageModuleName:
			m.moduleInput, _ = m.moduleInput.Update(msg)
		case StageProjectPath:
			m.pathInput, _ = m.pathInput.Update(msg)
		default:
			return m, nil
		}
		m.errorMsg = ""
		return m, nil
	case tea.KeyPressMsg:
		switch msg.String() {
		case "shift+tab":
			m.errorMsg = ""
		case "left", "ctrl+b":
			if m.stage != StageProjectName && m.stage != StageModuleName && m.stage != StageProjectPath {
				m.errorMsg = ""
			}
		case "ctrl+c", "esc":
			m.cancelled = true
			return m, tea.Quit
		}

		switch m.stage {
		case StageProjectName:
			switch msg.String() {
			case "enter":
				if strings.TrimSpace(m.projectInput.Value()) == "" {
					m.errorMsg = "Project name is required."
					return m, nil
				}
				m.openModule()
				return m, nil
			}
			var cmd tea.Cmd
			m.projectInput, cmd = m.projectInput.Update(msg)
			if strings.TrimSpace(m.projectInput.Value()) != "" {
				m.errorMsg = ""
			}
			return m, cmd

		case StageModuleName:
			switch msg.String() {
			case "shift+tab":
				m.stage = StageProjectName
				m.moduleInput.Blur()
				m.projectInput.Focus()
				return m, nil
			}

			switch msg.String() {
			case "enter":
				modulePath := strings.TrimSpace(m.moduleInput.Value())
				if err := validateNewProjectModulePath(modulePath); err != nil {
					m.errorMsg = err.Error()
					return m, nil
				}
				m.config.GoModuleName = modulePath
				m.stage = StagePreset
				m.moduleInput.Blur()
				m.errorMsg = ""
				return m, nil
			}
			var cmd tea.Cmd
			m.moduleInput, cmd = m.moduleInput.Update(msg)
			if m.errorMsg != "" && validateNewProjectModulePath(m.moduleInput.Value()) == nil {
				m.errorMsg = ""
			}
			return m, cmd

		case StagePreset:
			switch msg.String() {
			case "shift+tab", "ctrl+b", "left":
				m.stage = StageModuleName
				m.moduleInput.Focus()
			case "up", "k":
				m.preset.index = max(0, m.preset.index-1)
			case "down", "j":
				m.preset.index = min(len(wizardPresets)-1, m.preset.index+1)
			case "d":
				m.choosePreset(demoRoute)
			case "enter":
				m.choosePreset(directRoute)
			case "space":
				m.choosePreset(customizeRoute)
			}
			return m, nil
		case StageSelectComponents:
			if m.groupKey(msg.String()) {
				return m, nil
			}
			switch msg.String() {
			case "shift+tab", "ctrl+b", "left":
				m.rememberCustomSelection()
				m.stage = StagePreset
				m.errorMsg = ""
				return m, nil
			}

			switch msg.String() {
			case "enter":
				m.rememberCustomSelection()
				m.preset.route = customizeRoute
				m.applyComponentSelection()
				m.errorMsg = ""
				m.stage = StageHelpFormat
				return m, nil
			case "a":
				m.errorMsg = ""
				m.setAllComponents(true)
				return m, nil
			case "c":
				m.errorMsg = ""
				m.setAllComponents(false)
				return m, nil
			case "space":
				index := m.componentList.Index()
				item := m.componentList.Items()[index].(ListItem)
				if item.Key == project.ComponentCLI {
					return m, nil // prevent toggling CLI
				}
				if item.Selected {
					if blockedMessage, blocked := m.blockedDatabaseDeselectionMessage(item.Key); blocked {
						m.errorMsg = blockedMessage
						return m, nil
					}
				}
				definition, _ := project.ComponentDefinitionByKey(item.Key)
				if !item.Selected && definition.ExclusiveGroup != "" {
					m.deselectExclusiveComponents(item.Key, definition.ExclusiveGroup)
				}
				if item.Selected {
					m.deselectDependentComponents(item.Key)
				}
				item.Selected = !item.Selected
				m.componentList.SetItem(index, item)
				blockedMessage, blocked := m.blockedDeselectionMessage(item.Key, item.Selected)
				m.normalizeComponentSelections()
				if blocked {
					m.errorMsg = blockedMessage
				} else {
					m.errorMsg = ""
				}
				return m, nil
			}
			var cmd tea.Cmd
			before := m.componentList.Index()
			m.componentList, cmd = m.componentList.Update(msg)
			if before != m.componentList.Index() {
				m.errorMsg = ""
			}
			return m, cmd

		case StageDatabase:
			switch msg.String() {
			case "shift+tab", "ctrl+b", "left":
				m.stage = StagePreset
			case "up", "k":
				m.preset.database = max(0, m.preset.database-1)
			case "down", "j":
				m.preset.database = min(len(primaryDatabases)-1, m.preset.database+1)
			case "enter":
				for i, key := range primaryDatabases {
					m.setComponentSelected(key, i == m.preset.database)
				}
				m.applyComponentSelection()
				m.resetResourcePreview()
				m.stage = StageStarterKit
			}
			return m, nil
		case StageHelpFormat:
			switch msg.String() {
			case "shift+tab", "ctrl+b", "left":
				m.stage = StageSelectComponents
				return m, nil
			}
			switch msg.String() {
			case "enter":
				m.applyHelpFormatSelection()
				if m.starterKitApplicable {
					m.stage = StageStarterKit
				} else {
					m.config.Render.StarterKit = project.StarterKitNone
					m.config.Render.StarterKitOptions = nil
					m.stage = StageExtras
				}
				return m, nil
			}
			var cmd tea.Cmd
			m.helpFormatList, cmd = m.helpFormatList.Update(msg)
			m.applyHelpFormatSelection()
			return m, cmd

		case StageStarterKit:
			switch msg.String() {
			case "shift+tab", "ctrl+b", "left":
				m.stage = StageHelpFormat
				if m.preset.route != customizeRoute {
					m.stage = StagePreset
					if m.preset.index == fullStackPreset {
						m.stage = StageDatabase
					}
				}
				return m, nil
			}
			switch msg.String() {
			case "a", "A":
				if m.highlightedStarterKit() != project.StarterKitNone {
					if !m.components().Auth {
						m.setComponentSelected(project.ComponentAuth, true)
						m.normalizeComponentSelections()
						m.applyComponentSelection()
						m.resetResourcePreview()
						m.disableFrontendAuth = false
					} else {
						m.disableFrontendAuth = !m.disableFrontendAuth
					}
				}
				return m, nil
			case "space":
				if m.highlightedStarterKit() != project.StarterKitNone {
					m.componentLibrary = !m.componentLibrary
				}
				return m, nil
			case "enter":
				m.applyStarterKitSelection()
				m.stage = StageExtras
				if m.preset.route != customizeRoute {
					m.stage = StageAtlasSupport
				}
				return m, nil
			}
			var cmd tea.Cmd
			m.starterKitList, cmd = m.starterKitList.Update(msg)
			return m, cmd

		case StageExtras:
			switch msg.String() {
			case "shift+tab", "ctrl+b", "left":
				if m.preset.route == demoRoute {
					m.stage = StagePreset
				} else if m.starterKitApplicable {
					m.stage = StageStarterKit
				} else {
					m.stage = StageHelpFormat
				}
				return m, nil
			}
			switch msg.String() {
			case "up", "k":
				m.extrasIndex = max(0, m.extrasIndex-1)
				return m, nil
			case "down", "j":
				m.extrasIndex = min(2, m.extrasIndex+1)
				return m, nil
			case "space":
				m.extrasIndex = (m.extrasIndex + 1) % 3
				return m, nil
			case "enter":
				if m.preset.route == demoRoute && m.extrasIndex == 0 {
					m.stage = StagePreset
					return m, nil
				}
				m.applyExtrasSelection()
				m.errorMsg = ""
				m.stage = StageAtlasSupport
				return m, nil
			}

		case StageAtlasSupport:
			switch msg.String() {
			case "shift+tab", "ctrl+b", "left":
				m.restoreBeforeDemo()
				m.stage = StageExtras
				if m.preset.route == directRoute {
					m.stage = StagePreset
					if m.starterKitApplicable {
						m.stage = StageStarterKit
					}
				}
				return m, nil
			}
			switch msg.String() {
			case "enter":
				m.applyAtlasModeSelection()
				if m.atlasMode == atlasModeCustom {
					m.stage = StageAtlasAgents
				} else {
					m.openProjectPath()
				}
				return m, nil
			}
			var cmd tea.Cmd
			m.atlasModeList, cmd = m.atlasModeList.Update(msg)
			return m, cmd

		case StageAtlasAgents:
			switch msg.String() {
			case "shift+tab", "ctrl+b", "left":
				m.stage = StageAtlasSupport
				return m, nil
			}
			switch msg.String() {
			case "enter":
				if len(m.selectedAtlasAgents()) == 0 {
					m.errorMsg = "Select at least one agent or go back and choose Skip."
					return m, nil
				}
				m.errorMsg = ""
				m.stage = StageAtlasSurfaces
				return m, nil
			case "space":
				m.toggleAtlasAgentSelection()
				if len(m.selectedAtlasAgents()) != 0 {
					m.errorMsg = ""
				}
				return m, nil
			}
			var cmd tea.Cmd
			m.atlasAgentList, cmd = m.atlasAgentList.Update(msg)
			return m, cmd

		case StageAtlasSurfaces:
			switch msg.String() {
			case "shift+tab", "ctrl+b", "left":
				m.stage = StageAtlasAgents
				return m, nil
			}
			switch msg.String() {
			case "enter":
				if !m.selectedAtlasSurfaces().any() {
					m.errorMsg = "Select at least one install option or go back and choose Skip."
					return m, nil
				}
				m.errorMsg = ""
				m.openProjectPath()
				return m, nil
			case "space":
				m.toggleAtlasSurfaceSelection()
				if m.selectedAtlasSurfaces().any() {
					m.errorMsg = ""
				}
				return m, nil
			}
			var cmd tea.Cmd
			m.atlasSurfaceList, cmd = m.atlasSurfaceList.Update(msg)
			return m, cmd

		case StageProjectPath:
			switch msg.String() {
			case "shift+tab":
				if m.atlasMode == atlasModeCustom {
					m.stage = StageAtlasSurfaces
				} else {
					m.stage = StageAtlasSupport
				}
				return m, nil
			}

			switch msg.String() {
			case "enter":
				if err := m.validatePathInput(); err != nil {
					m.errorMsg = err.Error()
					return m, nil
				}
				m.targetPath = m.projectPath()
				proposal, err := m.defaultResourcePreparation()
				if err != nil {
					m.errorMsg = fmt.Sprintf("resolve App resources: %v", err)
					return m, nil
				}
				components := m.config.Render.Components
				if m.config.Render.Example == "gopher_eats" {
					components = project.ProjectComponents(&m.config)
				}
				preparation, err := prepareNewProjectTargetResources(
					m.targetPath,
					proposal.plan,
					components,
					proposal.serviceIntent,
				)
				if err != nil {
					m.errorMsg = err.Error()
					return m, nil
				}
				m.resourcePreparation = &preparation
				m.errorMsg = ""
				m.stage = StageConfirm
				return m, nil
			}
			var cmd tea.Cmd
			m.pathInput, cmd = m.pathInput.Update(msg)
			if err := m.validatePathInput(); err != nil {
				m.errorMsg = err.Error()
			} else {
				m.errorMsg = ""
			}
			return m, cmd

		case StageConfirm:
			switch msg.String() {
			case "d":
				m.picker.details = !m.picker.details
				return m, nil
			case "e":
				m.restoreBeforeDemo()
				m.preset.route = customizeRoute
				m.picker.details = false
				m.picker.expanded = false
				m.picker.grouped = true
				m.errorMsg = ""
				m.stage = StageSelectComponents
				return m, nil

			case "shift+tab", "ctrl+b", "left":
				m.stage = StageProjectPath
				m.pathInput.Focus()
				return m, nil
			}
			switch msg.String() {
			case "enter":
				if err := m.validateBeforeConfirm(); err != nil {
					m.errorMsg = err.Error()
					return m, nil
				}
				m.targetPath = m.projectPath()
				if err := m.finalizeConfig(); err != nil {
					m.errorMsg = err.Error()
					return m, nil
				}
				m.errorMsg = ""
				m.stage = StageDone
				return m, tea.Quit
			}
		}
	}

	return m, nil
}

// View renders the project wizard with stable panel widths for terminal redraws.
func (m model) View() tea.View {
	if m.stage == StageDone {
		return tea.NewView("")
	}
	var panels []string
	var actions []string

	// Project name panel.
	if m.stage == StageProjectName {
		panels = append(panels, m.panelWithTitle("Project Name", lipgloss.JoinVertical(
			lipgloss.Left,
			renderInputLine(m.projectInput),
		), m.termWidth, true))
		actions = []string{"Enter next", "Esc cancel"}
	} else {
		panels = append(panels, m.panelWithTitle("Project Name", normalStyle.Render(m.projectInput.Value()), m.termWidth, false))
	}

	// Module panel.
	if m.stage >= StageModuleName {
		if m.stage == StageModuleName {
			panels = append(panels, m.panelWithTitle("Go Module Path", lipgloss.JoinVertical(
				lipgloss.Left,
				renderInputLine(m.moduleInput),
			), m.termWidth, true))
			actions = []string{"Enter next", "Shift+Tab back", "Esc cancel"}
		} else {
			panels = append(panels, m.panelWithTitle("Go Module Path", normalStyle.Render(m.modulePreview()), m.termWidth, false))
		}
	}

	if m.stage == StagePreset {
		panels = append(panels, m.panelWithTitle("What are you building?", m.presetRows(), m.termWidth, true))
		actions = []string{"↑↓ move", "Space customize", "d demo apps", "Enter continue", "Shift+Tab back", "Esc cancel"}
	}
	// Components panel.
	if m.stage >= StageSelectComponents && m.preset.route != demoRoute {
		if m.stage == StageSelectComponents {
			var componentBody string
			if m.picker.grouped {
				componentBody = m.groupRows()
			} else {
				componentBody = m.renderComponentList(m.termWidth)
			}
			count := 0
			for _, it := range m.componentList.Items() {
				if it.(ListItem).Selected {
					count++
				}
			}
			if strings.TrimSpace(m.errorMsg) != "" {
				componentBody = lipgloss.JoinVertical(
					lipgloss.Left,
					componentBody,
					"",
					componentError(m.errorMsg, m.termWidth),
				)
			}
			panels = append(panels, m.panelWithTitleWithPadding(fmt.Sprintf("Components · %d selected", count), lipgloss.JoinVertical(
				lipgloss.Left,
				componentBody,
			), m.termWidth, true, 0, 1))
			actions = m.componentCommands()
		} else {
			componentNames := fmt.Sprintf("%s · %d selected", wizardPresets[m.preset.index].label, len(m.selectedComponentNames()))
			panels = append(panels, m.panelWithTitle("Components", normalStyle.Render(componentNames), m.termWidth, false))
		}
	}

	if m.stage >= StageDatabase && m.preset.route == directRoute && m.preset.index == fullStackPreset {
		if m.stage == StageDatabase {
			panels = append(panels, m.panelWithTitle("Primary database", m.databaseRows(), m.termWidth, true))
			actions = []string{"↑↓ move", "Enter next", "Shift+Tab back", "Esc cancel"}
		} else {
			panels = append(panels, m.panelWithTitle("Primary database", normalStyle.Render(componentLabel(m.selectedDatabaseComponentKey())), m.termWidth, false))
		}
	}
	// CLI help format panel.
	if m.stage >= StageHelpFormat && m.preset.route == customizeRoute {
		helpFormatSummary := m.selectedHelpFormatSummary()
		if m.stage == StageHelpFormat {
			panels = append(panels, m.renderHelpFormatPanel())
			actions = []string{"↑↓ move", "Enter next", "Shift+Tab back", "Esc cancel"}
		} else {
			panels = append(panels, m.panelWithTitle("Help Format", normalStyle.Render(helpFormatSummary), m.termWidth, false))
		}
	}

	// Starter kit panel.
	if m.stage >= StageStarterKit && m.starterKitApplicable && m.preset.route != demoRoute {
		starterKitSummary := m.selectedStarterKitSummary()
		if m.highlightedStarterKit() != project.StarterKitNone {
			starterKitSummary += " · Component library " + strings.ToLower(m.selectedComponentLibrarySummary()) + " · Auth " + strings.ToLower(m.frontendAuthSummary())
		}
		if m.stage == StageStarterKit {
			panels = append(panels, m.panelWithTitle("Starter Kit", lipgloss.JoinVertical(
				lipgloss.Left,
				strings.TrimRight(m.renderStarterKitList(m.termWidth)+"\n"+m.renderStarterKitOptions(), "\n"),
			), m.termWidth, true))
			actions = []string{"↑↓ move", "Enter next", "Shift+Tab back", "Esc cancel"}
			if m.highlightedStarterKit() != project.StarterKitNone {
				actions = append(actions, "Space toggle library", "A toggle Auth")
			}
		} else {
			panels = append(panels, m.panelWithTitle("Starter Kit", normalStyle.Render(starterKitSummary), m.termWidth, false))
		}
	}

	// Extras panel.
	if m.stage >= StageExtras && m.preset.route != directRoute {
		extrasSummary := m.selectedDemoSummary()
		if m.stage == StageExtras {
			onSelected := m.extrasIndex == 1
			offSelected := m.extrasIndex == 0
			offMarker := normalStyle.Render("○")
			onMarker := normalStyle.Render("○")
			if offSelected {
				offMarker = normalStyle.Render("●")
			}
			if onSelected {
				offMarker = normalStyle.Render("○")
				onMarker = normalStyle.Render("●")
			}
			extrasBody := lipgloss.JoinVertical(
				lipgloss.Left,
				func() string {
					offLabel := "Off"
					if m.preset.route == demoRoute {
						offLabel = "Back to presets"
					}
					label := listNameStyle.Render(offLabel)
					if offSelected {
						label = listFocusedNameStyle.Render(offLabel)
					}
					return offMarker + " " + label
				}(),
				func() string {
					label := listNameStyle.Render("Uptime Gopher (monitoring)")
					if onSelected {
						label = listFocusedNameStyle.Render("Uptime Gopher (monitoring)")
					}
					return onMarker + " " + label
				}(),
			)
			marker := normalStyle.Render("○")
			if m.extrasIndex == 2 {
				marker = normalStyle.Render("●")
			}
			extrasBody = lipgloss.JoinVertical(lipgloss.Left, extrasBody, marker+" "+listNameStyle.Render("Gopher Eats (multi-app pizza delivery)"))
			if onSelected {
				extrasBody = lipgloss.JoinVertical(
					lipgloss.Left,
					extrasBody,
					"",
					listDescStyle.Render("Demo currently requires MySQL. Your database choice returns when Demo is turned off."),
				)
			}
			panels = append(panels, m.panelWithTitle("Demo app", extrasBody, m.termWidth, true))
			actions = []string{"↑↓ move", "Enter next", "Shift+Tab back", "Esc cancel"}
		} else {
			panels = append(panels, m.panelWithTitle("Demo app", normalStyle.Render(extrasSummary), m.termWidth, false))
		}
	}

	// Atlas panel.
	if m.stage >= StageAtlasSupport {
		switch m.stage {
		case StageAtlasSupport:
			panels = append(panels, m.panelWithTitle("Agent support", lipgloss.JoinVertical(
				lipgloss.Left,
				m.renderAtlasModeList(m.termWidth),
				"",
				m.renderAtlasDetectedSummary(),
				m.renderAtlasInstallSummary(),
			), m.termWidth, true))
			actions = []string{"↑↓ move", "Enter next", "Shift+Tab back", "Esc cancel"}
		case StageAtlasAgents:
			panels = append(panels, m.panelWithTitle("Atlas - Agent Support · Agents", lipgloss.JoinVertical(
				lipgloss.Left,
				m.renderAtlasAgentList(m.termWidth),
			), m.termWidth, true))
			actions = []string{"↑↓ move", "Space toggle", "Enter next", "Shift+Tab back", "Esc cancel"}
		case StageAtlasSurfaces:
			panels = append(panels, m.panelWithTitle("Atlas - Agent Support · Install", lipgloss.JoinVertical(
				lipgloss.Left,
				m.renderAtlasSurfaceList(m.termWidth),
			), m.termWidth, true))
			actions = []string{"↑↓ move", "Space toggle", "Enter next", "Shift+Tab back", "Esc cancel"}
		default:
			panels = append(panels, m.panelWithTitle("Agent support", normalStyle.Render(m.atlasSummary()), m.termWidth, false))
		}
	}

	if m.stage == StageProjectPath {
		body := renderInputLine(m.pathInput)
		if m.errorMsg == "" {
			status, ok := m.pathStatus()
			if ok {
				body += "\n" + successStyle.Render("✓ "+status)
			} else {
				body += "\n" + statusErrorStyle.Render("▲ "+status)
			}
		}
		panels = append(panels, m.panelWithTitle("Project Path", body, m.termWidth, true))
		actions = []string{"Enter next", "Shift+Tab back", "Esc cancel"}
	}

	if m.stage == StageConfirm {
		details := "d details"
		if m.picker.details {
			details = "d collapse"
			panels = nil
			effective := project.ProjectComponents(&m.config)
			rows := []keyValue{{"Project", m.projectInput.Value()}, {"Go module", m.modulePreview()}, {"Path", m.projectPath()}}
			if m.extrasIndex != 0 {
				rows = append(rows, keyValue{"Demo app", m.selectedDemoSummary()})
			}
			if effective.WebUI && m.config.Render.StarterKit != project.StarterKitNone {
				rows = append(rows, keyValue{"Starter kit", m.selectedStarterKitSummary()}, keyValue{"Component library", m.selectedComponentLibrarySummary()}, keyValue{"Frontend Auth", m.frontendAuthSummary()})
			}
			rows = append(rows, keyValue{"Help format", m.selectedHelpFormatSummary()}, keyValue{"Agent support", m.atlasSummary()})
			if tools := newProjectDevelopmentToolsSummary(effective); tools != "" {
				rows = append(rows, keyValue{"Development tools", tools})
			}
			count := 0
			for _, g := range componentGroups {
				count += len(g.enabledNames(effective))
			}
			summary := fmt.Sprintf("%d components included", count)
			if count == 1 {
				summary = "1 component included"
			}
			confirmBody := renderKeyValueTable(rows, m.termWidth) + "\n\n  " + titleStyle.Render(summary)
			confirmBody += "\n" + m.reviewComponents(effective)
			panels = append(panels, m.panelWithTitle("Project details", confirmBody, m.termWidth, true))
		} else {
			path := titleStyle.Render(m.projectPath())
			width := m.termWidth
			if width == 0 {
				width = wizardWidth
			}
			question := ansi.Wrap("Create project in "+path+"?", max(16, width-5), "")
			panels = append(panels, "\n "+progressCurrentStyle.Render("◆")+" "+strings.ReplaceAll(question, "\n", "\n   "))
		}
		if m.extrasIndex == 1 {
			panels = append(panels, helpStyle.Render("   Uptime Gopher requires MySQL and replaces the starter kit."))
		} else if m.extrasIndex == 2 {
			panels = append(panels, helpStyle.Render("   Gopher Eats sets the components for all three Apps."))
		}
		actions = []string{details, "e edit components", "Enter create", "Shift+Tab back", "Esc cancel"}
	}
	view := ""
	if len(panels) > 0 {
		view = lipgloss.JoinVertical(lipgloss.Left, panels...)
	}
	if m.errorMsg != "" && m.stage != StageSelectComponents {
		width := m.termWidth
		if width <= 0 {
			width = wizardWidth
		}
		message := m.errorMsg
		if lipgloss.Width(message) > width-6 {
			if prefix, detail, ok := strings.Cut(message, ": "); ok && !strings.Contains(prefix, "/") {
				message = prefix + ":\n" + detail
			}
		}
		view += "\n  " + errorStyle.Render("▲ "+strings.ReplaceAll(ansi.Wrap(message, max(18, width-6), ""), "\n", "\n    "))
	}
	if len(actions) > 0 {
		view += "\n" + renderFooter(actions, m.termWidth)
	}
	if m.stage == StageProjectName {
		view = m.banner.view(lipgloss.Height(view)) + view
	}
	return tea.NewView(view + "\n")
}

// panelWithTitle centralizes panel with title behavior so callers follow the same contract.
func (m model) panelWithTitle(title, content string, termWidth int, active bool) string {
	return m.panelWithTitleWithPadding(title, content, termWidth, active, 1, 1)
}

// panelWithTitleWidth centralizes panel with title width behavior so callers follow the same contract.
func (m model) panelWithTitleWidth(title, content string, width int, active bool) string {
	return m.panelWithTitleWithPadding(title, content, width, active, 1, 1)
}

// componentError keeps wrapped lines one cell inside the component panel's unpadded left edge.
func componentError(message string, termWidth int) string {
	text := ansi.Wrap("Error "+message, wizardPanelWidth(termWidth)-4, "")
	return errorStyle.Render(" " + strings.ReplaceAll(text, "\n", "\n "))
}

// wizardPanelWidth accounts for the outer margins before adding panel borders.
func wizardPanelWidth(termWidth int) int {
	if termWidth <= 0 {
		termWidth = wizardWidth
	}
	return max(16, min(wizardWidth, termWidth)-2)
}

// panelWithTitleWithPadding reserves the border for the active choice and keeps past answers to one line.
func (m model) panelWithTitleWithPadding(title, content string, termWidth int, active bool, leftPad, rightPad int) string {
	width := wizardPanelWidth(termWidth)
	preview := strings.HasSuffix(title, "Preview")
	if !active && !preview {
		key := fmt.Sprintf("%-21s", title)
		if width < 52 {
			key = title
		}
		value := ansi.Truncate(strings.TrimSpace(content), max(4, width-lipgloss.Width(key)-5), "…")
		return " " + successStyle.Render("✓") + "  " + helpStyle.Render(key) + " " + value
	}
	mark := progressCurrentStyle.Render("◆")
	if preview {
		mark = helpStyle.Render("│")
	} else if m.errorMsg != "" {
		mark = errorStyle.Render("▲")
	}
	heading := titleStyle.Render(ansi.Truncate(title, width-6, "…"))
	rule := helpStyle.Render(strings.Repeat("─", max(0, width-lipgloss.Width(heading)-4)) + "╮")
	lines := []string{" " + mark + " " + heading + " " + rule}
	contentWidth := width - 2 - leftPad - rightPad
	for _, line := range strings.Split(ansi.Wrap(content, contentWidth, ""), "\n") {
		lines = append(lines, " "+helpStyle.Render("│")+strings.Repeat(" ", leftPad)+line+strings.Repeat(" ", max(0, contentWidth-lipgloss.Width(line))+rightPad)+helpStyle.Render("│"))
	}
	lines = append(lines, " "+helpStyle.Render("╰"+strings.Repeat("─", width-2)+"╯"))
	return strings.Join(lines, "\n")
}

// renderComponentList keeps the focused choice and its hint visible as the user moves.
func (m model) renderComponentList(termWidth int) string {
	items := m.componentList.Items()
	if len(items) == 0 {
		return ""
	}

	focus := m.componentList.Index()
	count := len(items)
	if m.termHeight > 0 {
		count = min(count, max(4, m.termHeight-12))
	}
	start := min(max(0, focus-count/2), len(items)-count)
	var rows []string
	for i := start; i < start+count; i++ {
		item := items[i].(ListItem)
		cursor := "  "
		dot := "○"
		style := listOptionMutedStyle
		if item.Selected {
			dot = "●"
			style = listNameStyle
		}
		if i == focus {
			cursor = "› "
			style = listFocusedNameStyle
		}
		indent := ""
		if def, ok := project.ComponentDefinitionByKey(item.Key); ok && def.Parent != "" {
			indent = "  "
		}
		rows = append(rows, style.Render(cursor+indent+dot+" "+item.Name))
	}
	current := items[focus].(ListItem)
	hint := current.Desc
	if current.Key == project.ComponentCLI {
		hint = "Required for all projects"
	}
	rows = append(rows, helpStyle.Render(fmt.Sprintf("  %d/%d  %s", focus+1, len(items), hint)))
	return strings.Join(rows, "\n")
}

// renderStarterKitList keeps the render starter kit list representation consistent.
func (m model) renderStarterKitList(termWidth int) string {
	items := m.starterKitList.Items()
	if len(items) == 0 {
		return ""
	}

	var rows []string
	for i, listItem := range items {
		item, ok := listItem.(StarterKitItem)
		if !ok {
			continue
		}
		isFocused := m.starterKitList.Index() == i
		caret := "  "
		if isFocused {
			caret = titleIndicatorStyle.Render("› ")
		}

		marker := normalStyle.Render("○")
		if isFocused {
			marker = lipgloss.NewStyle().Foreground(accentColor).Render("●")
		}

		labelStyle := listOptionMutedStyle
		if isFocused {
			labelStyle = listFocusedNameStyle
		}
		descStyle := listDescStyle
		if isFocused {
			descStyle = listFocusedDescStyle
		}
		line := caret + marker + " " + labelStyle.Render(item.Label)
		if isFocused && strings.TrimSpace(item.Desc) != "" {
			line += " " + descStyle.Render("· "+item.Desc)
		}
		rows = append(rows, line)
	}
	return lipgloss.JoinVertical(lipgloss.Left, rows...)
}

// frontendAuthSummary describes the effective UI independent of the API.
func (m model) frontendAuthSummary() string {
	if m.highlightedStarterKit() == project.StarterKitNone {
		return "Not applicable"
	}
	if m.config.Render.Components.Auth && !m.disableFrontendAuth {
		return "On"
	}
	return "Off"
}

// renderStarterKitOptions renders kit-specific choices as radio inputs that can grow into additional option rows.
func (m model) renderStarterKitOptions() string {
	if m.highlightedStarterKit() == project.StarterKitNone {
		return ""
	}

	lines := []string{normalStyle.Render("Options")}
	options := []starterKitOptionRow{
		{Label: "Component library", Enabled: m.componentLibrary},
		{Label: "Auth (A)", Enabled: m.components().Auth && !m.disableFrontendAuth},
	}
	for _, option := range options {
		onMarker := normalStyle.Render("○")
		offMarker := listFocusedNameStyle.Render("●")
		if option.Enabled {
			onMarker = listFocusedNameStyle.Render("●")
			offMarker = normalStyle.Render("○")
		}
		lines = append(lines,
			"  "+normalStyle.Render(option.Label),
			"    "+onMarker+" On",
			"    "+offMarker+" Off",
		)
	}
	return lipgloss.JoinVertical(lipgloss.Left, lines...)
}

// renderAtlasModeList keeps the render atlas mode list representation consistent.
func (m model) renderAtlasModeList(termWidth int) string {
	items := m.atlasModeList.Items()
	if len(items) == 0 {
		return ""
	}
	rows := []string{}
	for i, listItem := range items {
		item, ok := listItem.(AtlasModeItem)
		if !ok {
			continue
		}
		isFocused := m.atlasModeList.Index() == i
		caret := "  "
		if isFocused {
			caret = titleIndicatorStyle.Render("› ")
		}
		marker := normalStyle.Render("○")
		if isFocused {
			marker = lipgloss.NewStyle().Foreground(accentColor).Render("●")
		}
		labelStyle := listOptionMutedStyle
		descStyle := listDescStyle
		if isFocused {
			labelStyle = listFocusedNameStyle
			descStyle = listFocusedDescStyle
		}
		line := caret + marker + " " + labelStyle.Render(item.Label)
		if isFocused && strings.TrimSpace(item.Desc) != "" {
			line += " " + descStyle.Render("· "+item.Desc)
		}
		rows = append(rows, line)
	}
	return lipgloss.JoinVertical(lipgloss.Left, rows...)
}

// renderAtlasAgentList keeps the render atlas agent list representation consistent.
func (m model) renderAtlasAgentList(termWidth int) string {
	items := m.atlasAgentList.Items()
	if len(items) == 0 {
		return ""
	}
	rows := []string{}
	for i, listItem := range items {
		item, ok := listItem.(AtlasAgentItem)
		if !ok {
			continue
		}
		isFocused := m.atlasAgentList.Index() == i
		caret := "  "
		if isFocused {
			caret = titleIndicatorStyle.Render("› ")
		}
		marker := normalStyle.Render("○")
		if item.Selected {
			marker = successStyle.Render("●")
		}
		if isFocused {
			glyph := "○"
			if item.Selected {
				glyph = "●"
			}
			marker = lipgloss.NewStyle().Foreground(accentColor).Render(glyph)
		}
		labelStyle := listOptionMutedStyle
		if item.Selected {
			labelStyle = listNameStyle
		}
		if isFocused {
			labelStyle = listFocusedNameStyle
		}
		desc := "available"
		if item.Detected {
			desc = "detected"
		}
		line := caret + marker + " " + labelStyle.Render(item.DisplayName) + " " + listDescStyle.Render("· "+desc)
		rows = append(rows, line)
	}
	return lipgloss.JoinVertical(lipgloss.Left, rows...)
}

// renderAtlasSurfaceList keeps the render atlas surface list representation consistent.
func (m model) renderAtlasSurfaceList(termWidth int) string {
	items := m.atlasSurfaceList.Items()
	if len(items) == 0 {
		return ""
	}
	rows := []string{}
	for i, listItem := range items {
		item, ok := listItem.(AtlasSurfaceItem)
		if !ok {
			continue
		}
		isFocused := m.atlasSurfaceList.Index() == i
		caret := "  "
		if isFocused {
			caret = titleIndicatorStyle.Render("› ")
		}
		marker := normalStyle.Render("○")
		if item.Selected {
			marker = successStyle.Render("●")
		}
		if isFocused {
			glyph := "○"
			if item.Selected {
				glyph = "●"
			}
			marker = lipgloss.NewStyle().Foreground(accentColor).Render(glyph)
		}
		labelStyle := listOptionMutedStyle
		if item.Selected {
			labelStyle = listNameStyle
		}
		if isFocused {
			labelStyle = listFocusedNameStyle
		}
		line := caret + marker + " " + labelStyle.Render(item.Label)
		if isFocused && strings.TrimSpace(item.Desc) != "" {
			line += " " + listDescStyle.Render("· "+item.Desc)
		}
		rows = append(rows, line)
	}
	return lipgloss.JoinVertical(lipgloss.Left, rows...)
}

// renderHelpFormatPanel keeps formatter previews adjacent to the selected option.
func (m model) renderHelpFormatPanel() string {
	selection := m.panelWithTitleWidth("Help Format", m.renderHelpFormatList(), m.termWidth, true)
	highlighted := m.highlightedHelpFormat()
	if m.termWidth >= 118 {
		gap := 2
		available := m.termWidth - gap*2
		leftWidth := available / 3
		middleWidth := available / 3
		rightWidth := available - leftWidth - middleWidth
		previews := lipgloss.JoinHorizontal(
			lipgloss.Top,
			m.panelWithTitleWidth("Framework Preview", renderHelpPreview(project.HelpFormatFramework, leftWidth-6), leftWidth, highlighted == project.HelpFormatFramework),
			strings.Repeat(" ", gap),
			m.panelWithTitleWidth("Guided Preview", renderHelpPreview(project.HelpFormatGuided, middleWidth-6), middleWidth, highlighted == project.HelpFormatGuided),
			strings.Repeat(" ", gap),
			m.panelWithTitleWidth("External CLI Preview", renderHelpPreview(project.HelpFormatExternalCLI, rightWidth-6), rightWidth, highlighted == project.HelpFormatExternalCLI),
		)
		return lipgloss.JoinVertical(lipgloss.Left, selection, previews)
	}
	return lipgloss.JoinVertical(
		lipgloss.Left,
		selection,
		m.panelWithTitleWidth("Preview", m.shortHelpPreview(highlighted), m.termWidth, true),
	)
}

// shortHelpPreview leaves enough room for the choices above the example.
func (m model) shortHelpPreview(format project.HelpFormat) string {
	lines := strings.Split(renderHelpPreview(format, m.termWidth-6), "\n")
	if m.termHeight > 0 && len(lines) > max(3, m.termHeight-16) {
		end := max(2, m.termHeight-17)
		if !strings.HasPrefix(ansi.Strip(lines[end-1]), " ") && end > 2 {
			end--
		}
		lines = append(lines[:end], "…")
	}
	return strings.Join(lines, "\n")
}

// renderHelpFormatList mirrors radio behavior because the Bubble list chrome is hidden.
func (m model) renderHelpFormatList() string {
	var rows []string
	for i, listItem := range m.helpFormatList.Items() {
		item := listItem.(HelpFormatItem)
		isFocused := m.helpFormatList.Index() == i
		caret := "  "
		if isFocused {
			caret = progressCurrentStyle.Render("› ")
		}
		labelStyle := listNameStyle
		if isFocused {
			labelStyle = listFocusedNameStyle
		}
		marker := normalStyle.Render("○")
		if isFocused {
			marker = normalStyle.Render("●")
		}
		line := caret + marker + " " + labelStyle.Render(item.Label)
		if isFocused && strings.TrimSpace(item.Desc) != "" {
			line += " " + listDescStyle.Render("· "+item.Desc)
		}
		rows = append(rows, line)
	}
	return lipgloss.JoinVertical(lipgloss.Left, rows...)
}

// highlightedHelpFormat reports the formatter currently under the cursor for live previews.
func (m model) highlightedHelpFormat() project.HelpFormat {
	index := m.helpFormatList.Index()
	if index < 0 || index >= len(m.helpFormatList.Items()) {
		return project.DefaultHelpFormat()
	}
	item, ok := m.helpFormatList.Items()[index].(HelpFormatItem)
	if !ok {
		return project.DefaultHelpFormat()
	}
	return project.NormalizeHelpFormat(item.Key)
}

// selectedHelpFormatSummary renders the committed or previewed formatter label for summary panels.
func (m model) selectedHelpFormatSummary() string {
	helpFormat := project.NormalizeHelpFormat(m.config.Render.HelpFormat)
	if m.stage == StageHelpFormat {
		helpFormat = m.highlightedHelpFormat()
	}
	if definition, ok := project.HelpFormatDefinitionByKey(helpFormat); ok {
		return definition.Label
	}
	return "Framework"
}

// renderHelpPreview clips real formatter output so wide examples fit inside wizard panels.
func renderHelpPreview(format project.HelpFormat, width int) string {
	preview := help.Preview(string(project.NormalizeHelpFormat(format)))
	lines := strings.Split(preview, "\n")
	for i, line := range lines {
		lines[i] = lipgloss.NewStyle().MaxWidth(maxInt(20, width)).Render(line)
	}
	return strings.Join(lines, "\n")
}

// highlightedStarterKit returns the committed or previewed starter-kit selection.
func (m model) highlightedStarterKit() project.StarterKit {
	if !m.config.Render.Components.WebUI || m.config.Render.Components.DemoApp {
		return project.StarterKitNone
	}
	starterKit := project.NormalizeStarterKit(m.config.Render.StarterKit)
	if m.stage == StageStarterKit {
		index := m.starterKitList.Index()
		if index >= 0 && index < len(m.starterKitList.Items()) {
			if item, ok := m.starterKitList.Items()[index].(StarterKitItem); ok {
				starterKit = project.NormalizeStarterKit(item.Key)
			}
		}
	}
	return starterKit
}

// selectedStarterKitSummary centralizes selected starter kit summary behavior so callers follow the same contract.
func (m model) selectedStarterKitSummary() string {
	starterKit := m.highlightedStarterKit()
	if definition, ok := project.StarterKitDefinitionByKey(starterKit); ok {
		return definition.Label
	}
	return "None"
}

// selectedComponentLibrarySummary reports whether the selected starter kit includes its showcase.
func (m model) selectedComponentLibrarySummary() string {
	if m.highlightedStarterKit() == project.StarterKitNone {
		return "Not applicable"
	}
	if m.config.Render.StarterKitOptions.ComponentLibraryEnabled() {
		return "On"
	}
	return "Off"
}

// renderAtlasDetectedSummary keeps the render atlas detected summary representation consistent.
func (m model) renderAtlasDetectedSummary() string {
	detected := []string{}
	for _, listItem := range m.atlasAgentList.Items() {
		item, ok := listItem.(AtlasAgentItem)
		if ok && item.Detected {
			detected = append(detected, item.DisplayName)
		}
	}
	if len(detected) == 0 {
		return labelKeyStyle.Render("Detected") + " " + labelSepStyle.Render("»") + " " + normalStyle.Render("None")
	}
	return labelKeyStyle.Render("Detected") + " " + labelSepStyle.Render("»") + " " + normalStyle.Render(strings.Join(detected, ", "))
}

// renderAtlasInstallSummary keeps the render atlas install summary representation consistent.
func (m model) renderAtlasInstallSummary() string {
	if m.previewAtlasMode() == atlasModeSkip {
		return labelKeyStyle.Render("Will install") + " " + labelSepStyle.Render("»") + " " + normalStyle.Render("Nothing")
	}
	selectedAgents := m.previewAtlasAgents()
	surfaces := m.previewAtlasSurfaceNames()
	if len(selectedAgents) == 0 || len(surfaces) == 0 {
		return labelKeyStyle.Render("Will install") + " " + labelSepStyle.Render("»") + " " + normalStyle.Render("Nothing")
	}
	var names []string
	for _, agent := range selectedAgents {
		names = append(names, agents.DisplayName(agent))
	}
	if !m.noGlobal {
		surfaces = append(surfaces, "user-wide agent discovery")
		if slices.Contains(surfaces, "MCP") {
			surfaces = append(surfaces, "user-wide MCP router")
		}
	}
	return labelKeyStyle.Render("Will install") + " " + labelSepStyle.Render("»") + " " + normalStyle.Render(strings.Join(names, ", ")+" · "+strings.Join(surfaces, ", "))
}

// atlasSummary centralizes atlas summary behavior so callers follow the same contract.
func (m model) atlasSummary() string {
	if m.atlasMode == atlasModeSkip {
		return "Skip"
	}
	selectedAgents := m.selectedAtlasAgents()
	surfaces := m.selectedAtlasSurfaceNames()
	if len(selectedAgents) == 0 || len(surfaces) == 0 {
		return "Skip"
	}
	display := make([]string, 0, len(selectedAgents))
	for _, agent := range selectedAgents {
		display = append(display, agents.DisplayName(agent))
	}
	return strings.Join(display, ", ") + " · " + strings.Join(surfaces, ", ")
}

// previewAtlasMode centralizes preview atlas mode behavior so callers follow the same contract.
func (m model) previewAtlasMode() atlasMode {
	index := m.atlasModeList.Index()
	if index < 0 || index >= len(m.atlasModeList.Items()) {
		return atlasModeRecommended
	}
	item, ok := m.atlasModeList.Items()[index].(AtlasModeItem)
	if !ok {
		return atlasModeRecommended
	}
	return item.Mode
}

// previewAtlasAgents centralizes preview atlas agents behavior so callers follow the same contract.
func (m model) previewAtlasAgents() []string {
	mode := m.previewAtlasMode()
	if mode == atlasModeSkip {
		return nil
	}
	if mode != atlasModeCustom {
		return append([]string(nil), m.atlasRecommendations...)
	}
	return m.selectedCustomAtlasAgents()
}

// previewAtlasSurfaceNames centralizes preview atlas surface names behavior so callers follow the same contract.
func (m model) previewAtlasSurfaceNames() []string {
	switch m.previewAtlasMode() {
	case atlasModeSkip:
		return nil
	case atlasModeMinimal:
		return []string{"guidelines"}
	case atlasModeRecommended:
		return []string{"guidelines", "skills", "MCP"}
	default:
		return m.selectedAtlasSurfaceNames()
	}
}

// selectedAtlasSurfaceNames centralizes selected atlas surface names behavior so callers follow the same contract.
func (m model) selectedAtlasSurfaceNames() []string {
	selection := m.selectedAtlasSurfaces()
	names := []string{}
	if selection.guidelines {
		names = append(names, "guidelines")
	}
	if selection.skills {
		names = append(names, "skills")
	}
	if selection.mcp {
		names = append(names, "MCP")
	}
	return names
}

// selectedComponentNames reports effective render choices so temporary Demo constraints are described truthfully.
func (m model) selectedComponentNames() []string {
	components := m.config.Render.Components
	definitions := project.ProjectWizardComponentDefinitions()
	comps := make([]string, 0, len(definitions))
	for _, definition := range definitions {
		if components.Enabled(definition.Key) {
			comps = append(comps, definition.Label)
		}
	}
	return comps
}

// renderInputLine keeps the render input line representation consistent.
func renderInputLine(input textinput.Model) string {
	view := input.View()
	width := input.Width()
	if width < lipgloss.Width(view) {
		width = lipgloss.Width(view)
	}
	if width < 24 {
		width = 24
	}
	padding := strings.Repeat(" ", width-lipgloss.Width(view))
	return view + padding
}

// indentBlock centralizes indent block behavior so callers follow the same contract.
func indentBlock(content string, padLeft int) string {
	if padLeft <= 0 {
		return content
	}
	lines := strings.Split(content, "\n")
	pad := strings.Repeat(" ", padLeft)
	for i, line := range lines {
		lines[i] = pad + line
	}
	return strings.Join(lines, "\n")
}

type keyValue struct {
	key   string
	value string
}

// renderKeyValueTable keeps the render key value table representation consistent.
func renderKeyValueTable(rows []keyValue, width int) string {
	if len(rows) == 0 {
		return ""
	}
	longestKey := 0
	normalized := make([]keyValue, 0, len(rows))
	for _, row := range rows {
		key := strings.TrimSpace(row.key)
		value := strings.TrimSpace(row.value)
		if key == "" {
			continue
		}
		if value == "" {
			value = "<pending>"
		}
		if w := lipgloss.Width(key); w > longestKey {
			longestKey = w
		}
		normalized = append(normalized, keyValue{key: key, value: value})
	}
	if len(normalized) == 0 {
		return ""
	}

	var lines []string
	for _, row := range normalized {
		key := labelKeyStyle.Render(fmt.Sprintf("%*s", longestKey, row.key))
		value := normalStyle.Render(row.value)
		if width > 0 {
			value = strings.ReplaceAll(ansi.Wrap(value, max(12, width-longestKey-11), ""), "\n", "\n"+strings.Repeat(" ", longestKey+3))
		}
		separator := labelSepStyle.Render("»")
		lines = append(lines, key+" "+separator+" "+value)
	}
	table := indentBlock(lipgloss.JoinVertical(lipgloss.Left, lines...), 2)
	return table
}

// styledTextInput centralizes styled text input behavior so callers follow the same contract.
func styledTextInput() textinput.Model {
	base := lipgloss.NewStyle().Foreground(primaryText)
	ti := textinput.New()
	ti.Prompt = ""
	styles := ti.Styles()
	styles.Focused.Prompt = base
	styles.Focused.Text = base
	styles.Focused.Placeholder = helpStyle
	styles.Blurred.Prompt = base
	styles.Blurred.Text = base
	styles.Blurred.Placeholder = helpStyle
	styles.Cursor.Color = primaryText
	ti.SetStyles(styles)
	ti.SetWidth(34)
	return ti
}

// setAllComponents changes projected capabilities while retaining the current database implementation.
func (m *model) setAllComponents(selected bool) {
	databaseKey := m.selectedDatabaseComponentKey()
	for idx, listItem := range m.componentList.Items() {
		item := listItem.(ListItem)
		if item.Name == "CLI" {
			item.Selected = true
			m.componentList.SetItem(idx, item)
			continue
		}
		if project.IsAppDatabaseComponent(item.Key) {
			item.Selected = selected && item.Key == databaseKey
			m.componentList.SetItem(idx, item)
			continue
		}
		item.Selected = selected
		m.componentList.SetItem(idx, item)
	}
	m.normalizeComponentSelections()
}

// selectedDatabaseComponentKey keeps an explicit engine selected and otherwise returns the catalog default.
func (m model) selectedDatabaseComponentKey() project.ComponentKey {
	for _, listItem := range m.componentList.Items() {
		item := listItem.(ListItem)
		if item.Selected && project.IsAppDatabaseComponent(item.Key) {
			return item.Key
		}
	}
	for _, definition := range project.ComponentCatalog() {
		if definition.DefaultSelected && project.IsAppDatabaseComponent(definition.Key) {
			return definition.Key
		}
	}
	return project.ComponentDatabaseMySQL
}

// setComponentSelected updates one concrete wizard component row.
func (m *model) setComponentSelected(key project.ComponentKey, selected bool) {
	for idx, listItem := range m.componentList.Items() {
		item := listItem.(ListItem)
		if item.Key != key {
			continue
		}
		item.Selected = selected
		m.componentList.SetItem(idx, item)
		return
	}
}

// deselectExclusiveComponents centralizes deselect exclusive components behavior so callers follow the same contract.
func (m *model) deselectExclusiveComponents(selectedKey project.ComponentKey, group string) {
	for _, definition := range project.ComponentCatalog() {
		if definition.Key == selectedKey || definition.ExclusiveGroup != group {
			continue
		}
		m.setComponentSelected(definition.Key, false)
	}
}

// deselectDependentComponents removes transitive children because leaving them selected would create invalid late-stage state.
func (m *model) deselectDependentComponents(key project.ComponentKey) {
	changed := true
	disabled := map[project.ComponentKey]bool{key: true}
	for changed {
		changed = false
		for _, definition := range project.ComponentCatalog() {
			if disabled[definition.Key] {
				continue
			}
			if definition.Parent == "" {
				continue
			}
			if !disabled[definition.Parent] {
				continue
			}
			disabled[definition.Key] = true
			changed = true
		}
	}
	for dependent := range disabled {
		if dependent == key {
			continue
		}
		m.setComponentSelected(dependent, false)
	}
}

// blockedDeselectionMessage explains when normalization restores a required capability.
func (m *model) blockedDeselectionMessage(key project.ComponentKey, nowSelected bool) (string, bool) {
	if nowSelected {
		return "", false
	}
	current := m.selectedComponentConfig()
	resolved := current.WithResolvedDependencies()
	if !resolved.Enabled(key) {
		return "", false
	}

	definition, ok := project.ComponentDefinitionByKey(key)
	if !ok {
		return "That component is still required by another selected component.", true
	}

	var blockers []string
	for _, candidate := range project.ComponentCatalog() {
		if !current.Enabled(candidate.Key) {
			continue
		}
		for _, required := range candidate.Requires {
			if required == key {
				blockers = append(blockers, candidate.Label)
				break
			}
		}
	}

	if len(blockers) == 0 {
		return fmt.Sprintf("%s remains enabled because another selected component requires it.", definition.Label), true
	}
	return fmt.Sprintf("%s remains enabled because %s requires it.", definition.Label, strings.Join(blockers, ", ")), true
}

// blockedDatabaseDeselectionMessage prevents required capabilities from losing their last concrete database.
func (m model) blockedDatabaseDeselectionMessage(key project.ComponentKey) (string, bool) {
	if !project.IsAppDatabaseComponent(key) {
		return "", false
	}
	for _, listItem := range m.componentList.Items() {
		item := listItem.(ListItem)
		if item.Key != key && item.Selected && project.IsAppDatabaseComponent(item.Key) {
			return "", false
		}
	}
	blockers := m.databaseCapabilityBlockers()
	if len(blockers) == 0 {
		return "", false
	}
	return fmt.Sprintf("Database remains enabled because %s requires it.", strings.Join(blockers, " or ")), true
}

// databaseCapabilityBlockers returns wizard selections that require a database without prescribing its driver.
func (m model) databaseCapabilityBlockers() []string {
	blockers := make([]string, 0, 3)
	for _, listItem := range m.componentList.Items() {
		item := listItem.(ListItem)
		if !item.Selected {
			continue
		}
		switch item.Key {
		case project.ComponentRBAC:
			blockers = append(blockers, "Persistent roles")
		case project.ComponentAuth:
			blockers = append(blockers, "Auth")
		case project.ComponentOAuth:
			blockers = append(blockers, "OAuth")
		}
	}
	if m.demoAppEnabled {
		blockers = append(blockers, "Demo App")
	}
	return blockers
}

// selectedComponentConfig expands concrete wizard rows into render flags and supplies a database required by auth.
func (m *model) selectedComponentConfig() project.Components {
	components := m.config.Render.Components
	for _, definition := range project.ProjectWizardComponentDefinitions() {
		components.SetEnabled(definition.Key, false)
	}
	for _, item := range m.componentList.Items() {
		it := item.(ListItem)
		if !it.Selected {
			continue
		}
		components.SetEnabled(it.Key, true)
	}
	if (components.Auth || components.OAuth || components.RBAC || m.demoAppEnabled) && !components.HasDatabase() {
		components.SetEnabled(m.selectedDatabaseComponentKey(), true)
	}
	return components
}

// normalizeComponentSelections reflects resolved dependencies through concrete wizard rows.
func (m *model) normalizeComponentSelections() {
	components := m.selectedComponentConfig().WithResolvedDependencies()
	for idx, listItem := range m.componentList.Items() {
		item := listItem.(ListItem)
		item.Selected = components.Enabled(item.Key)
		m.componentList.SetItem(idx, item)
	}
}

// projectSlug centralizes project slug behavior so callers follow the same contract.
func (m model) projectSlug() string {
	name := strings.TrimSpace(m.projectInput.Value())
	if name == "" {
		return "<pending>"
	}
	name = strings.ToLower(name)
	parts := strings.Fields(name)
	slug := strings.Join(parts, "-")
	return slug
}

// modulePreview centralizes module preview behavior so callers follow the same contract.
func (m model) modulePreview() string {
	if val := strings.TrimSpace(m.moduleInput.Value()); val != "" {
		return val
	}
	slug := m.projectSlug()
	if slug == "<pending>" {
		return "github.com/you/<module>"
	}
	return "github.com/you/" + slug
}

// openProjectPath follows a renamed project until the developer supplies a destination.
func (m *model) openProjectPath() {
	m.stage = StageProjectPath
	if current := m.pathInput.Value(); current == "" || current == m.suggestedPath {
		m.suggestedPath = m.defaultTargetPath()
		m.pathInput.SetValue(m.suggestedPath)
	}
	m.pathInput.Focus()
}

// defaultTargetPath centralizes default target path behavior so callers follow the same contract.
func (m model) defaultTargetPath() string {
	wd, err := os.Getwd()
	if err != nil {
		return ""
	}
	entries, err := os.ReadDir(wd)
	if err == nil && len(entries) == 0 {
		return wd
	}
	slug := m.projectSlug()
	if slug == "<pending>" || slug == "" {
		return wd
	}
	return filepath.Join(wd, slug)
}

// projectPath centralizes project path behavior so callers follow the same contract.
func (m model) projectPath() string {
	input := strings.TrimSpace(m.pathInput.Value())
	if input == "" {
		wd, err := os.Getwd()
		if err != nil {
			return "<unknown>"
		}
		// suggest cwd if empty, otherwise cwd/slug
		entries, err := os.ReadDir(wd)
		if err == nil && len(entries) == 0 {
			return wd
		}
		slug := m.projectSlug()
		if slug == "<pending>" || slug == "" {
			return wd
		}
		return filepath.Join(wd, slug)
	}

	if filepath.IsAbs(input) {
		return filepath.Clean(input)
	}

	wd, err := os.Getwd()
	if err != nil {
		return filepath.Clean(input)
	}
	return filepath.Clean(filepath.Join(wd, input))
}

// validateBeforeConfirm blocks confirmation until path, resource, and service contracts describe one renderable project.
func (m model) validateBeforeConfirm() error {
	if strings.TrimSpace(m.projectInput.Value()) == "" {
		return fmt.Errorf("Project name is required.")
	}
	if err := validateNewProjectModulePath(m.moduleInput.Value()); err != nil {
		return err
	}

	if err := m.validatePathInput(); err != nil {
		return err
	}
	_, err := m.selectedResourcePreparation()
	if err != nil {
		return fmt.Errorf("App resources are invalid: %w", err)
	}

	return nil
}

// validatePathInput centralizes validate path input behavior so callers follow the same contract.
func (m model) validatePathInput() error {
	target := m.projectPath()
	info, err := os.Stat(target)
	if err != nil {
		if os.IsNotExist(err) {
			return nil // will create
		}
		return fmt.Errorf("Cannot stat target path: %v", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("Target path is not a directory: %s", target)
	}
	entries, err := os.ReadDir(target)
	if err != nil {
		return fmt.Errorf("Cannot read target path: %v", err)
	}
	if len(entries) > 0 {
		if m.allowNonEmpty {
			return nil
		}
		return fmt.Errorf("Target path is not empty: %s", target)
	}
	return nil
}

// pathStatus centralizes path status behavior so callers follow the same contract.
func (m model) pathStatus() (string, bool) {
	target := m.projectPath()
	info, err := os.Stat(target)
	if err != nil {
		if os.IsNotExist(err) {
			return "Path does not exist. It will be created.", true
		}
		return "Cannot stat target path.", false
	}
	if !info.IsDir() {
		return "Path is not a directory.", false
	}
	entries, err := os.ReadDir(target)
	if err != nil {
		return "Cannot read target path.", false
	}
	if len(entries) > 0 {
		if m.allowNonEmpty {
			return "Path exists and is not empty. Existing files will be preserved.", true
		}
		return "Path is not empty.", false
	}
	return "Path exists and is empty.", true
}

// ensureNewProjectConfigCanBeWritten prevents `forj new` from reinitializing an existing GoForj project.
func ensureNewProjectConfigCanBeWritten(configPath string) error {
	if _, err := os.Stat(configPath); err == nil {
		return fmt.Errorf("target already contains .goforj.yml: %s", configPath)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("cannot stat .goforj.yml: %w", err)
	}
	return nil
}

// renderFooter wraps between shortcuts so keys stay beside their actions.
func renderFooter(actions []string, termWidth int) string {
	if termWidth <= 0 {
		termWidth = wizardWidth
	}
	var lines []string
	text := ""
	for i, action := range actions {
		if i > 0 && strings.HasPrefix(action, "Enter ") && len(actions) >= 5 && text != "" {
			lines = append(lines, "  "+text)
			text = ""
		}
		if text != "" && lipgloss.Width(text+"   "+action) > termWidth-4 {
			lines = append(lines, "  "+text)
			text = ""
		}
		if text != "" {
			text += "   "
		}
		text += action
	}
	return helpStyle.Render(strings.Join(append(lines, "  "+text), "\n"))
}

// newProjectDevelopmentToolsSummary lists generated Compose tooling separately from App services.
func newProjectDevelopmentToolsSummary(components project.Components) string {
	tools := []string{}
	if components.Mail && components.Docker {
		tools = append(tools, "Mailpit")
	}
	if components.Observability && components.Docker {
		tools = append(tools, "VictoriaMetrics")
	}
	if components.Grafana && components.Docker {
		tools = append(tools, "Grafana")
	}
	return strings.Join(tools, " · ")
}

// packageJSONHasNpmDev checks whether the target-local frontend defines an npm dev script.
func packageJSONHasNpmDev(root string) bool {
	if strings.TrimSpace(root) == "" {
		return false
	}
	path := filepath.Join(root, projectlayout.FrontendDir(".", project.DefaultApp()), "package.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}

	var pkg map[string]interface{}
	if err := json.Unmarshal(data, &pkg); err != nil {
		return false
	}

	scripts, ok := pkg["scripts"].(map[string]interface{})
	if !ok {
		return false
	}

	_, exists := scripts["dev"]
	return exists
}

// NewProjectCmd owns interactive and schema-driven project creation.
type NewProjectCmd struct {
	// Directory supplies convenient defaults for a named child directory.
	Directory string
	// Verbose includes per-stage render counts in the interactive wizard.
	Verbose bool
	// Schema emits the versioned creation contract without starting the wizard.
	Schema bool
	// NoInteraction selects argument-driven creation instead of the terminal wizard.
	NoInteraction bool
	// Name is the new project's display name.
	Name string
	// Module is the new project's Go module path.
	Module string
	// Path is the new or empty destination directory.
	Path string
	// Components lists catalog keys; an empty value selects no optional components.
	Components string
	// StarterKit selects a catalog frontend scaffold.
	StarterKit string
	// ComponentLibrary includes the starter kit component examples.
	ComponentLibrary bool
	// FrontendAuth selects the starter kit login UI independently of API access.
	FrontendAuth string
	// HelpFormat selects the generated CLI help formatter.
	HelpFormat string
	// Atlas selects a noninteractive agent-support preset.
	Atlas string
	// AtlasAgents selects explicit catalog agents for the custom preset.
	AtlasAgents string
	// NoGlobal keeps agent configuration local to the Project.
	NoGlobal bool
	// AtlasSurfaces selects explicit integration surfaces for the custom preset.
	AtlasSurfaces string
	// Demo adds the framework demo profile.
	Demo bool
	// Example selects an additional runnable reference app while preserving the legacy demo flag.
	Example string

	// AllowNonEmpty lets advanced users intentionally initialize inside a directory that already has files.
	AllowNonEmpty bool

	logger   *logger.AppLogger
	renderer *ProjectRenderer
}

// NewNewProjectCmd creates a project creation command.
func NewNewProjectCmd(logger *logger.AppLogger, renderer *ProjectRenderer) *NewProjectCmd {
	return &NewProjectCmd{
		logger:   logger,
		renderer: renderer,
	}
}

// Define exposes the project wizard as the `forj new` command.
func (c *NewProjectCmd) Define(cmd *command.Command) {
	cmd.Name("new").Summary("Create a GoForj project")
	cmd.Arg(&c.Directory).Optional().Help("Project directory name, for example myapp")
	cmd.Flag(&c.Verbose).Short('v').Help("Show detailed project rendering counts")
	cmd.Flag(&c.Schema).Help("Print the versioned JSON creation schema")
	cmd.Flag(&c.NoInteraction).Help("Create using explicit options without a terminal wizard")
	cmd.Flag(&c.Name).Help("Project display name")
	cmd.Flag(&c.Module).Help("Go module path")
	cmd.Flag(&c.Path).Help("New project directory")
	cmd.Flag(&c.Components).Default("@default").Help("Comma-separated component keys")
	cmd.Flag(&c.StarterKit).Default("none").Help("Frontend starter kit")
	cmd.Flag(&c.FrontendAuth).Default("auto").Help("Starter kit Auth UI: auto, on or off. On enables Go Auth")
	cmd.Flag(&c.ComponentLibrary).Default(true).Help("Include starter component examples")
	cmd.Flag(&c.HelpFormat).Default("framework").Help("Generated CLI help format")
	cmd.Flag(&c.Atlas).Default("recommended").Help("Agent support preset: recommended, minimal, custom, skip")
	cmd.Flag(&c.AtlasAgents).Default("@default").Help("Comma-separated agent keys for custom Atlas support")
	cmd.Flag(&c.NoGlobal).Help("Skip automatic setup of user-wide agent discovery and MCP registration")
	cmd.Flag(&c.AtlasSurfaces).Default("@default").Help("Comma-separated integration keys for custom Atlas support")
	cmd.Flag(&c.Demo).Help("Include the framework demo application")
	cmd.Flag(&c.Example).Help("Reference app: gopher_eats")
	cmd.Flag(&c.AllowNonEmpty).Help("Allow creating a project in a non-empty directory")
}

// openModule keeps named creation and the first wizard step in sync.
func (m *model) openModule() {
	m.config.ProjectName = m.projectInput.Value()
	m.banner.frame = bannerFrames - 1
	m.stage = StageModuleName
	m.projectInput.Blur()
	m.moduleInput.Placeholder = "example.com/" + m.projectSlug()
	m.moduleInput.Focus()
	m.moduleInput.CharLimit = 128
	m.moduleInput.SetWidth(40)
	m.errorMsg = ""
}

// directoryDefaults keeps the positional shortcut inside a single child directory.
func (c *NewProjectCmd) directoryDefaults() error {
	if c.Directory == "" {
		return nil
	}
	if c.Name != "" || c.Path != "" {
		return fmt.Errorf("use either a directory argument or --name and --path")
	}
	if len([]rune(c.Directory)) > 64 || strings.ContainsAny(c.Directory, `/\`) || strings.TrimSpace(c.Directory) != c.Directory {
		return fmt.Errorf("use a single project directory name of up to 64 characters")
	}
	module := "example.com/" + c.Directory
	if err := validateNewProjectModulePath(module); err != nil {
		return err
	}
	c.Name, c.Path = c.Directory, c.Directory
	if c.Module == "" {
		c.Module = module
	}
	return nil
}

// Run selects schema discovery, argument-driven creation, or the interactive project wizard.
func (c *NewProjectCmd) Run() error {
	if c.Schema {
		return writeProjectCreationSchema()
	}
	if err := c.directoryDefaults(); err != nil {
		return err
	}
	if c.NoInteraction {
		m, err := c.noninteractiveModel()
		if err != nil {
			return err
		}
		return c.createProject(m)
	}
	wizard := initialModelWithOptions(newProjectModelOptions{
		allowNonEmpty: c.AllowNonEmpty,
	})
	wizard.noGlobal = c.NoGlobal
	if c.Directory != "" {
		wizard.projectInput.SetValue(c.Name)
		wizard.pathInput.SetValue(c.Path)
		wizard.moduleInput.SetValue(c.Module)
		wizard.openModule()
	} else {
		wizard.banner = newProjectBanner()
	}
	resultModel, err := tea.NewProgram(wizard).Run()
	if err != nil {
		return projectWizardError(err)
	}

	m, ok := resultModel.(model)
	if !ok {
		return fmt.Errorf("failed to capture wizard model")
	}

	if m.cancelled {
		return nil
	}
	return c.createProject(m)
}

// createProject publishes one completed wizard model without changing process-wide working-directory state.
func (c *NewProjectCmd) createProject(m model) error {
	if m.stage != StageDone {
		return fmt.Errorf("project wizard must be completed before creation")
	}
	if err := validateNewProjectModulePath(m.config.GoModuleName); err != nil {
		return err
	}
	var targetPath string
	targetPath = m.targetPath
	if targetPath == "" {
		targetPath = m.projectPath()
	}
	if targetPath == "" {
		return fmt.Errorf("target path could not be determined")
	}
	targetPath, err := filepath.Abs(targetPath)
	if err != nil {
		return fmt.Errorf("resolve target path: %w", err)
	}

	if err := validateNewResourceLayout(targetPath); err != nil {
		return err
	}
	if err := os.MkdirAll(targetPath, 0755); err != nil {
		return fmt.Errorf("failed to create target path: %w", err)
	}

	// Existing directories may contain owner-defined npm configuration or lifecycle scripts.
	entries, readErr := os.ReadDir(targetPath)

	// StageConfirm finalized the model before the wizard returned it for publication.
	m.targetPath = targetPath

	var buf bytes.Buffer
	encoder := yaml.NewEncoder(&buf)
	encoder.SetIndent(2)
	if err := encoder.Encode(m.config); err != nil {
		return fmt.Errorf("failed to encode .goforj.yml: %w", err)
	}
	configPath := filepath.Join(targetPath, ".goforj.yml")
	if err := ensureNewProjectConfigCanBeWritten(configPath); err != nil {
		return err
	}
	configFile, err := os.OpenFile(configPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return fmt.Errorf("create .goforj.yml without replacing existing files: %w", err)
	}
	_, writeErr := configFile.Write(buf.Bytes())
	closeErr := configFile.Close()
	if writeErr != nil {
		return fmt.Errorf("write .goforj.yml: %w", writeErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close .goforj.yml: %w", closeErr)
	}

	// project renderer
	preparation, err := m.selectedResourcePreparation()
	if err != nil {
		return fmt.Errorf("resolve App resources: %w", err)
	}
	i := ComponentRenderInput{
		renderAll:          true,
		initializeProject:  true,
		installFrontend:    readErr == nil && len(entries) == 0 && m.config.Render.Components.WebUI && project.NormalizeStarterKit(m.config.Render.StarterKit) != project.StarterKitNone,
		root:               targetPath,
		resourcePlan:       preparation.plan,
		localServiceIntent: preparation.serviceIntent,
		serviceConsumers:   preparation.serviceConsumers,
	}
	label := "Rendering project files"
	if i.installFrontend {
		label = "Rendering project files and installing frontend dependencies"
	}
	loader := console.NewLoader(label)
	if err := loader.Start(); err != nil {
		return err
	}
	if err := c.renderer.renderWithLoader(i, loader); err != nil {
		return fmt.Errorf("create project in %s: %w", targetPath, err)
	}
	if c.Verbose || c.renderer.renderTimingEnabled() {
		c.renderer.printRenderDetails()
	}

	var sessionHint string
	if m.atlasInstallEnabled() {
		err = runWithLoader("Installing Atlas agent support", func() error {
			_, installErr := install.NewInstaller().Install(context.Background(), m.atlasInstallOptions(targetPath))
			return installErr
		})
		if err != nil {
			return fmt.Errorf("install Atlas in %s: %w", targetPath, err)
		}
		if !c.NoGlobal {
			details := io.Discard
			if c.Verbose {
				details = os.Stdout
			}
			changed := install.InstallDiscoveryTo(details, m.selectedAtlasAgents(), false, m.selectedAtlasSurfaces().mcp)
			sessionHint = atlasSessionHint(changed && !c.Verbose)
		}
		if c.NoInteraction {
			clioutput.Result("Installed Atlas agent support" + sessionHint)
		}
	}
	if c.NoInteraction {
		clioutput.Result("Project initialized at " + targetPath)
		c.renderer.printNextSteps()
	} else {
		fmt.Println(c.renderer.creationSummary(m.atlasSummary() + sessionHint))
	}

	return nil
}

// runWithLoader keeps project work synchronous while the shared console loader owns animation cleanup.
func runWithLoader(message string, fn func() error) error {
	loader := console.NewLoader(message)
	if err := loader.Start(); err != nil {
		return err
	}
	defer loader.Stop()
	return fn()
}

// validateNewResourceLayout protects existing source when a Project is created in a nonempty directory.
func validateNewResourceLayout(root string) error {
	if err := generate.ValidateResourceLayout(root, ""); err != nil {
		return err
	}
	for _, artifact := range generate.ResourceArtifacts() {
		if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(artifact.Namespaced))); err == nil {
			return fmt.Errorf("target already contains resource source %s", artifact.Namespaced)
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// projectWizardError keeps unattended setup actionable when the wizard cannot acquire a terminal.
func projectWizardError(err error) error {
	if strings.Contains(err.Error(), "could not open TTY") {
		return fmt.Errorf("The project wizard needs a terminal.\nRun forj new --schema to see available options.\nExample  forj new --no-interaction --name Ledger --path ./ledger --module example.com/ledger --components cli --atlas skip")
	}
	return fmt.Errorf("run project wizard: %w", err)
}
