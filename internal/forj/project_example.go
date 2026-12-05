package forj

import (
	"fmt"
	"io/fs"
	"strings"

	"github.com/goforj/goforj/project"
)

// configureGopherEats gives each executable only the capabilities used by its role.
func configureGopherEats(config *project.Config) {
	config.Render.Example = "gopher_eats"
	config.Render.StarterKit = project.StarterKitVue
	config.Render.StarterKitOptions = project.NewStarterKitOptions(false)
	config.Render.Components = project.Components{CLI: true, WebAPI: true, WebUI: true, Events: true, Metrics: true, Observability: true, Grafana: true, Docker: true}
	if config.Apps == nil {
		config.Apps = make(map[string]project.AppConfig)
	}
	for name, components := range map[string]project.Components{
		"kitchen":  {CLI: true, WebAPI: true, Events: true, Jobs: true},
		"delivery": {CLI: true, WebAPI: true, Events: true},
	} {
		if _, exists := config.Apps[name]; !exists {
			config.Apps[name] = project.AppConfig{Components: components, StarterKit: project.StarterKitNone}
		}
	}
}

// gopherEatsServiceIntent defaults the demo broker to local while preserving explicit service placement.
func gopherEatsServiceIntent(intent project.LocalServiceIntent) project.LocalServiceIntent {
	for _, key := range []project.ServiceKey{project.ServiceQueueNATS, project.ServiceEventsNATS} {
		if _, selected := intent.Mode(key); !selected {
			intent = intent.WithMode(key, project.LocalServiceModeLocal)
		}
	}
	return intent
}

// scaffoldGopherEats creates editable example code without replacing application-owned changes on rerender.
func (p *ProjectRenderer) scaffoldGopherEats() error {
	return fs.WalkDir(templatesFS, "gopher_eats/internal", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".tmpl") {
			return nil
		}
		destination := strings.TrimSuffix(strings.TrimPrefix(path, "gopher_eats/"), ".tmpl")
		return p.writeTemplateMappingsOnce([]templateMapping{mapTemplateTo(path, destination)})
	})
}

// scaffoldGopherEatsFrontend overlays the reference UI once while retaining the Vue starter's pinned toolchain.
func (p *ProjectRenderer) scaffoldGopherEatsFrontend() error {
	if exists, err := p.workspace.exists("cmd/app/frontend/src/eats/model.ts"); err != nil {
		return err
	} else if exists {
		return nil
	}
	return p.copyRawPathToDest("gopher_eats/frontend", "cmd/app/frontend")
}

// prepareExampleConfig applies example selections shared by render and upgrade inspection.
func prepareExampleConfig(config *project.Config) error {
	switch config.Render.Example {
	case "":
		return nil
	case "gopher_eats":
		if config.Render.Components.DemoApp {
			return fmt.Errorf("Gopher Eats and Uptime Gopher cannot be selected together")
		}
	default:
		return fmt.Errorf("unknown reference example %q", config.Render.Example)
	}
	if _, exists := config.Apps["kitchen"]; !exists {
		configureGopherEats(config)
	}
	if !config.Render.Components.WebUI || !config.Render.Components.WebAPI || !config.Render.Components.Events || config.Render.StarterKit != project.StarterKitVue || !config.Apps["kitchen"].Components.WebAPI || !config.Apps["kitchen"].Components.Jobs || !config.Apps["kitchen"].Components.Events || !config.Apps["delivery"].Components.WebAPI || !config.Apps["delivery"].Components.Events {
		return fmt.Errorf("Gopher Eats requires the Vue storefront, Web API and Events in each App, and kitchen Jobs")
	}
	return nil
}

// prepareExample applies the example's project-local development and resource defaults.
func (p *ProjectRenderer) prepareExample(input *ComponentRenderInput) error {
	if err := prepareExampleConfig(p.config); err != nil {
		return err
	}
	if p.config.Render.Example == "" {
		return nil
	}
	if p.config.Dev.Apps == nil {
		p.config.Dev.Apps = make(map[string]project.DevApp)
	}
	for _, name := range []string{"app", "kitchen", "delivery"} {
		if _, exists := p.config.Dev.Apps[name]; !exists {
			p.config.Dev.Apps[name] = generatedDevAppConfig(p.config, project.AppForName(name), "")
		}
	}
	if len(p.config.Dev.Pre) == 0 {
		p.config.Dev.Pre = []project.DevTask{{Name: "Run Docker Compose", Cmd: dockerComposeUpDevCommand(p.config.Render.Components)}}
		if len(p.config.Dev.Down) == 0 {
			p.config.Dev.Down = []project.DevTask{{Name: "Docker Compose Down", Cmd: dockerComposeDownDevCommand()}}
		}
	}
	if exists, err := p.workspace.exists(".env"); err != nil {
		return err
	} else if !exists {
		plan, err := project.DefaultResourcePlan(project.ProjectComponents(p.config))
		if err != nil {
			return err
		}
		for _, key := range []project.ResourceKey{project.ResourceQueue, project.ResourceEvents} {
			plan = plan.WithSelection(key, project.DriverSelection{Active: "nats", Supported: []string{"nats"}})
		}
		input.resourcePlan = plan
		input.localServiceIntent = gopherEatsServiceIntent(input.localServiceIntent)
	}
	return nil
}

// selectedDemoSummary keeps wizard review labels aligned with the selected reference application.
func (m model) selectedDemoSummary() string {
	if m.config.Render.Example == "gopher_eats" {
		return "Gopher Eats (multi-app pizza delivery)"
	}
	if m.config.Render.Components.DemoApp {
		return "Uptime Gopher (monitoring)"
	}
	return "Off"
}
