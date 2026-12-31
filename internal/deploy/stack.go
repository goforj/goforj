package deploy

import (
	"fmt"
	"maps"

	"goforj.dev/internal/compose"
	"goforj.dev/internal/descriptor"
	"goforj.dev/project"
)

// setImage gives each App one build so its migration runs the exact image that will serve traffic.
func (s *deploymentStack) setImage(name, image, arch string) {
	app := s.Services[name]
	app["build"] = image
	app["platform"] = "linux/" + arch
	app["image"] = releaseImageName(s.Name, name, image)
	app["pull_policy"] = "never"
	if migration, ok := s.Services["migrate_"+name]; ok {
		migration["image"] = app["image"]
		migration["platform"] = app["platform"]
		migration["pull_policy"] = "never"
	}
}

// deploymentStack keeps GoForj command routing and Compose services in sync.
type deploymentStack struct {
	source        string
	work          *releaseWork
	generation    string
	releaseID     string
	proxyEngine   string
	Listeners     deploymentListeners `yaml:"-"`
	passwordKeys  map[string]string   // Compose volume to its password variable in the production .env.
	dbDrivers     []string
	dbManaged     bool
	rollbackState *rollbackSwitch
	handoffInputs compose.Inputs
	legacyProxy   bool
	nativeProxy   bool
	probeNGINX    bool
	Migrations    []string                       `yaml:"-"`
	Ingress       string                         `yaml:"-"`
	Roles         map[string]deploymentAppReport `yaml:"-"`
	Domain        string                         `yaml:"-"`
	Networks      map[string]any                 `yaml:"networks,omitempty"`
	Name          string
	Services      map[string]map[string]any
	Volumes       map[string]deploymentVolume
	HTTPApps      []string                     `yaml:"-"`
	Apps          map[string]map[string]string `yaml:"-"`
}

// newDeploymentStack isolates project resources using Compose's project name.
func newDeploymentStack(name string) deploymentStack {
	return deploymentStack{
		source:       ".",
		Roles:        make(map[string]deploymentAppReport),
		Name:         name,
		Services:     make(map[string]map[string]any),
		Volumes:      make(map[string]deploymentVolume),
		passwordKeys: make(map[string]string),
		Apps:         make(map[string]map[string]string),
	}
}

// addApp keeps enabled roles together so process-local queues continue to work.
func (s *deploymentStack) addApp(app descriptor.App, c project.Components, settings map[string]string) {
	service := app.Name
	var roles []string
	if len(app.Runtimes) > 0 {
		roles = append(roles, "http")
	}
	if c.Jobs {
		roles = append(roles, "worker")
	}
	if c.Scheduler {
		roles = append(roles, "scheduler")
	}
	s.Roles[service] = deploymentAppReport{Roles: roles, webUI: c.WebUI}
	volume := service + "-data"
	s.Volumes[volume] = deploymentVolume{}
	env := map[string]string{"FORJ_APP": app.Name, "APP_ENV": "production", "APP_DEBUG": "0", "LIGHTHOUSE_ENABLED": "false"}
	spec := map[string]any{
		"restart": "unless-stopped",
		// Rendering replaces this ownership marker with the service's build ID.
		"labels":            map[string]string{deploymentBuildLabel: "portable"},
		"stop_grace_period": appStopGracePeriod(app.Name, settings),
		"environment":       env,
		"env_file":          []string{".env"},
		"volumes":           []string{volume + ":/data"},
	}
	if len(app.Runtimes) > 0 {
		s.HTTPApps = append(s.HTTPApps, app.Name)
		port := fmt.Sprint(app.Runtimes[0].DefaultPort)
		env["API_HTTP_HOST"] = "0.0.0.0"
		env["API_HTTP_PORT"] = port
		// Clear the higher-priority dotenv alias so Compose can still override API_HTTP_PORT.
		env["PORT"] = ""
		spec["ports"] = []string{"127.0.0.1::" + port}
		spec["healthcheck"] = map[string]any{"test": []string{"CMD", "/app", "health", "--url", "http://127.0.0.1:" + port, "--fail"}, "interval": "5s", "timeout": "4s", "retries": 6}
	}
	if c.HasDatabase() {
		migration := "migrate_" + service
		s.Migrations = append(s.Migrations, migration)
		s.Services[migration] = map[string]any{
			"command":           []string{"migrate"},
			"environment":       env,
			"env_file":          spec["env_file"],
			"volumes":           spec["volumes"],
			"stop_grace_period": spec["stop_grace_period"],
		}
		spec["depends_on"] = map[string]any{migration: map[string]string{"condition": "service_completed_successfully"}}
		if c.DatabaseSQLite {
			setSQLiteDatabase(env)
		}
	}
	pinAppEnvironment(app.Name, env)
	s.Services[service] = spec
	s.Apps[app.Name] = map[string]string{"service": service, "binary": "/app"}
}

// pinAppEnvironment keeps App overlays aligned with the generated listener, runtime policy and data paths.
// App identity is pinned directly because the runtime excludes it from App overlays.
func pinAppEnvironment(name string, env map[string]string) {
	prefix := project.AppEnvironmentPrefix(name)
	if prefix == "" {
		return
	}
	for key, value := range maps.Clone(env) {
		if key == "FORJ_APP" {
			continue
		}
		env[prefix+"_"+key] = value
	}
}

// configureIngress preserves the same services, volumes and environment for any external proxy.
func (s *deploymentStack) configureIngress(ingress string) {
	s.Ingress = ingress
	if ingress != "external" {
		return
	}
	for _, name := range s.HTTPApps {
		service := s.Services[name]
		delete(service, "ports")
		app := s.Roles[name]
		app.InternalPort = service["environment"].(map[string]string)["API_HTTP_PORT"]
		s.Roles[name] = app
		service["expose"] = []string{app.InternalPort}
	}
}
