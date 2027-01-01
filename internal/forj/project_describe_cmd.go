package forj

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"

	"goforj.dev/command"
	"goforj.dev/internal/descriptor"
	"goforj.dev/internal/projectlayout"
	"goforj.dev/project"
	"goforj.dev/version"
)

const (
	// projectDescribeSchemaVersion identifies the first static project descriptor schema.
	projectDescribeSchemaVersion = 1
	// projectDescribeCapability identifies the CLI contract implemented by this command.
	projectDescribeCapability = "project-descriptor.v1"
	// projectDescribeServiceRequirementsCapability identifies the optional service-intent projection.
	projectDescribeServiceRequirementsCapability = "service-requirements.v1"
)

// ProjectDescribeReport is the stable static project descriptor returned to machine consumers.
type ProjectDescribeReport struct {
	SchemaVersion       int                             `json:"schema_version"`
	Project             ProjectDescribeProject          `json:"project"`
	GoForj              ProjectDescribeGoForj           `json:"goforj"`
	Apps                []descriptor.App                `json:"apps"`
	ServiceRequirements []descriptor.ServiceRequirement `json:"service_requirements"`
}

// ProjectDescribeProject identifies one project without exposing its filesystem location or environment.
type ProjectDescribeProject struct {
	Name         string `json:"name"`
	Module       string `json:"module"`
	ConfigDigest string `json:"config_digest"`
}

// ProjectDescribeGoForj describes the CLI and generated-project capabilities relevant to the static contract.
type ProjectDescribeGoForj struct {
	Version          string                          `json:"version"`
	CLICapabilities  []string                        `json:"cli_capabilities"`
	GeneratedProject ProjectDescribeGeneratedProject `json:"generated_project"`
}

// ProjectDescribeGeneratedProject describes generated-project compatibility without inspecting runtime state.
type ProjectDescribeGeneratedProject struct {
	Generation   string   `json:"generation"`
	Capabilities []string `json:"capabilities"`
}

// ProjectDescribeCmd emits the static project descriptor for a machine consumer.
type ProjectDescribeCmd struct {
	JSON bool

	stdout     io.Writer
	root       string
	loadConfig func() (*project.Config, error)
	discover   func(string) (projectlayout.Discovery, error)
	cliVersion func() string
}

// Define declares the machine-oriented project descriptor command.
func (c *ProjectDescribeCmd) Define(cmd *command.Command) {
	cmd.Name("project:describe").Summary("Describe static project topology as JSON")
	cmd.Flag(&c.JSON).Help("Print the versioned JSON project descriptor")
}

// Run emits exactly one descriptor, resolves project-owned topology in memory, and never starts generated code.
func (c *ProjectDescribeCmd) Run() error {
	if !c.JSON {
		return fmt.Errorf("project:describe requires --json")
	}
	loadConfig := c.loadConfig
	if loadConfig == nil {
		loadConfig = project.LoadProjectConfig
	}
	config, err := loadConfig()
	if err != nil {
		return fmt.Errorf("load project configuration: %w", err)
	}
	root := c.root
	if root == "" {
		root = "."
	}
	discover := c.discover
	if discover == nil {
		discover = projectlayout.Discover
	}
	discovery, err := discover(root)
	if err != nil {
		return fmt.Errorf("discover project Apps: %w", err)
	}
	cliVersion := c.cliVersion
	if cliVersion == nil {
		cliVersion = version.String
	}
	serviceRequirements, err := descriptor.ServiceRequirements(root, config)
	if err != nil {
		return fmt.Errorf("resolve project service requirements: %w", err)
	}
	report, err := newProjectDescribeReport(config, discovery, cliVersion(), serviceRequirements)
	if err != nil {
		return err
	}
	return c.writeReport(report)
}

// newProjectDescribeReport derives a secret-free static projection from configuration and conventional App markers.
func newProjectDescribeReport(config *project.Config, discovery projectlayout.Discovery, cliVersion string, serviceRequirements []descriptor.ServiceRequirement) (ProjectDescribeReport, error) {
	if config == nil {
		return ProjectDescribeReport{}, fmt.Errorf("project configuration is required")
	}
	apps := descriptor.Apps(config, discovery.RuntimeApps(config))
	digest, err := projectDescribeDigest(config, apps, serviceRequirements)
	if err != nil {
		return ProjectDescribeReport{}, err
	}
	return ProjectDescribeReport{
		SchemaVersion: projectDescribeSchemaVersion,
		Project: ProjectDescribeProject{
			Name:         config.ProjectName,
			Module:       config.GoModuleName,
			ConfigDigest: digest,
		},
		GoForj: ProjectDescribeGoForj{
			Version:         cliVersion,
			CLICapabilities: []string{projectDescribeCapability, projectDescribeServiceRequirementsCapability, devStartupProgressCapability},
			GeneratedProject: ProjectDescribeGeneratedProject{
				Generation:   config.Render.GoForjVersion,
				Capabilities: []string{},
			},
		},
		Apps:                apps,
		ServiceRequirements: serviceRequirements,
	}, nil
}

// projectDescribeDigest hashes normalized non-secret topology instead of raw configuration or dotenv bytes.
func projectDescribeDigest(config *project.Config, apps []descriptor.App, serviceRequirements ...[]descriptor.ServiceRequirement) (string, error) {
	type appTopology struct {
		Name       string             `json:"name"`
		Components project.Components `json:"components"`
	}
	appNames := make([]string, 0, len(config.Apps))
	for name := range config.Apps {
		appNames = append(appNames, name)
	}
	sort.Strings(appNames)
	configuredApps := make([]appTopology, 0, len(appNames))
	for _, name := range appNames {
		configuredApps = append(configuredApps, appTopology{
			Name:       name,
			Components: descriptor.AppComponents(config, name),
		})
	}
	payload := struct {
		ProjectName   string                          `json:"project_name"`
		ModuleName    string                          `json:"module_name"`
		Components    project.Components              `json:"components"`
		Configured    []appTopology                   `json:"configured_apps"`
		AvailableApps []descriptor.App                `json:"available_apps"`
		Services      []descriptor.ServiceRequirement `json:"service_requirements"`
	}{
		ProjectName:   config.ProjectName,
		ModuleName:    config.GoModuleName,
		Components:    config.Render.Components.WithResolvedDependencies(),
		Configured:    configuredApps,
		AvailableApps: apps,
	}
	if len(serviceRequirements) > 0 {
		payload.Services = serviceRequirements[0]
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("encode normalized project topology: %w", err)
	}
	sum := sha256.Sum256(encoded)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// writeReport writes a single JSON object and preserves empty arrays for schema consumers.
func (c *ProjectDescribeCmd) writeReport(report ProjectDescribeReport) error {
	if report.GoForj.CLICapabilities == nil {
		report.GoForj.CLICapabilities = []string{}
	}
	if report.GoForj.GeneratedProject.Capabilities == nil {
		report.GoForj.GeneratedProject.Capabilities = []string{}
	}
	if report.Apps == nil {
		report.Apps = []descriptor.App{}
	}
	if report.ServiceRequirements == nil {
		report.ServiceRequirements = []descriptor.ServiceRequirement{}
	}
	for index := range report.Apps {
		if report.Apps[index].Runtimes == nil {
			report.Apps[index].Runtimes = []descriptor.Runtime{}
		}
	}
	for index := range report.ServiceRequirements {
		if report.ServiceRequirements[index].Consumers == nil {
			report.ServiceRequirements[index].Consumers = []string{}
		}
		if report.ServiceRequirements[index].Endpoints == nil {
			report.ServiceRequirements[index].Endpoints = []descriptor.ServiceEndpoint{}
		}
	}
	stdout := c.stdout
	if stdout == nil {
		stdout = os.Stdout
	}
	if err := json.NewEncoder(stdout).Encode(report); err != nil {
		return fmt.Errorf("write project descriptor: %w", err)
	}
	return nil
}
