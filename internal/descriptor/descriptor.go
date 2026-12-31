// Package descriptor projects static Project topology for CLI and deployment consumers.
package descriptor

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"goforj.dev/internal/generate"
	"goforj.dev/internal/projectlayout"
	"goforj.dev/internal/resourceenv"
	"goforj.dev/project"
)

// App describes one available App and its conventional runtime intent.
type App struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Entrypoint string    `json:"entrypoint"`
	Runtimes   []Runtime `json:"runtimes"`
}

// Runtime describes one generated runtime without claiming an effective environment-selected port.
type Runtime struct {
	ID            string `json:"id"`
	Kind          string `json:"kind"`
	DefaultPort   int    `json:"default_port"`
	PublicURL     bool   `json:"public_url"`
	ReadinessPath string `json:"readiness_path"`
}

// ServiceRequirement describes one secret-free service contract selected by the project.
type ServiceRequirement struct {
	ID         string            `json:"id"`
	ServiceKey string            `json:"service_key"`
	Kind       string            `json:"kind"`
	Driver     string            `json:"driver"`
	Owner      string            `json:"owner"`
	Lifecycle  string            `json:"lifecycle"`
	Consumers  []string          `json:"consumers"`
	Endpoints  []ServiceEndpoint `json:"endpoints"`
}

// ServiceEndpoint describes one native service endpoint without exposing its address.
type ServiceEndpoint struct {
	ID         string `json:"id"`
	Protocol   string `json:"protocol"`
	NativePort int    `json:"native_port"`
	Visibility string `json:"visibility"`
}

// ServiceInventory ties the service topology to the database drivers that
// generated Apps can actually use, without exposing any configuration values.
type ServiceInventory struct {
	Requirements    []ServiceRequirement
	DatabaseDrivers []string
}

// ServiceRequirements resolves project-owned dotenv topology without applying it to the process.
func ServiceRequirements(root string, config *project.Config) ([]ServiceRequirement, error) {
	inventory, err := ResolveServices(root, config)
	return inventory.Requirements, err
}

// ResolveServices keeps all Apps, their migrations and the descriptor on
// one Project snapshot, even if an editor replaces a dotenv file mid-plan.
func ResolveServices(root string, config *project.Config) (ServiceInventory, error) {
	components := project.ProjectComponents(config)
	plan, err := project.DefaultResourcePlan(components)
	if err != nil {
		return ServiceInventory{}, fmt.Errorf("default resource plan: %w", err)
	}
	layers, err := resourceenv.ReadDotenvLayers(root)
	if err != nil {
		return ServiceInventory{}, err
	}
	var inventory ServiceInventory
	source := layers.Source()
	// A source-only checkout without either dotenv file still uses the
	// component defaults. Named drivers come from the generator's inputs.
	if _, ok := plan.Selection(project.ResourceDatabase); ok {
		selection, err := generate.ProjectDatabaseSelection(root, layers)
		if err != nil {
			return ServiceInventory{}, fmt.Errorf("resolve compiled database drivers: %w", err)
		}
		inventory.DatabaseDrivers = selection.Supported
		if len(source) > 0 {
			plan = plan.WithSelection(project.ResourceDatabase, selection)
		}
	}
	knownApps := projectlayout.RuntimeApps(root, config)
	knownAppNames := make([]string, 0, len(knownApps))
	for _, app := range knownApps {
		knownAppNames = append(knownAppNames, app.Name)
	}
	consumers, err := resourceenv.ResolveConsumers(source, plan, components, config, knownAppNames...)
	if err != nil {
		return ServiceInventory{}, fmt.Errorf("resolve effective resource consumers: %w", err)
	}
	intent := resourceenv.ResolveServiceIntent(source, project.LocalServiceIntent{})
	servicePlan, err := project.ResolveServicePlanWithConsumers(plan, components, intent, consumers)
	if err != nil {
		return ServiceInventory{}, fmt.Errorf("resolve service plan: %w", err)
	}
	inventory.Requirements = serviceRequirementProjection(servicePlan, consumers)
	return inventory, nil
}

// serviceRequirementProjection converts the internal plan into the stable descriptor contract.
func serviceRequirementProjection(servicePlan project.ServicePlan, consumers []project.EffectiveResourceConsumer) []ServiceRequirement {
	projected := make([]ServiceRequirement, 0, len(servicePlan.Requirements))
	usedIDs := map[string]int{}
	for _, requirement := range servicePlan.Requirements {
		consumerNames := serviceConsumers(requirement, consumers)
		baseID := "requirement." + serviceIdentifier(string(requirement.Key))
		if len(requirement.ActiveConsumers) > 0 {
			parts := append([]string(nil), requirement.ActiveConsumers...)
			sort.Strings(parts)
			baseID += "." + serviceIdentifier(strings.Join(parts, "."))
		} else {
			baseID += ".available"
		}
		usedIDs[baseID]++
		id := baseID
		if usedIDs[baseID] > 1 {
			id = fmt.Sprintf("%s.%d", baseID, usedIDs[baseID])
		}
		owner := serviceOwner(requirement.State)
		endpoints := serviceEndpoints(requirement.Key, owner, id)
		if len(endpoints) == 0 {
			continue
		}
		projected = append(projected, ServiceRequirement{
			ID:         id,
			ServiceKey: string(requirement.Key),
			Kind:       serviceKind(requirement, consumers),
			Driver:     serviceDriver(requirement, consumers),
			Owner:      owner,
			Lifecycle:  "project",
			Consumers:  consumerNames,
			Endpoints:  endpoints,
		})
	}
	sort.SliceStable(projected, func(left, right int) bool { return projected[left].ID < projected[right].ID })
	return projected
}

// serviceConsumers maps internal resource identities onto descriptor App IDs.
func serviceConsumers(requirement project.ServiceRequirement, consumers []project.EffectiveResourceConsumer) []string {
	seen := map[string]struct{}{}
	apps := make([]string, 0, len(requirement.ActiveConsumers))
	for _, active := range requirement.ActiveConsumers {
		for _, consumer := range consumers {
			if consumer.Consumer != active || !consumerMatchesService(consumer, requirement) {
				continue
			}
			app := consumerApp(consumer.Consumer)
			if _, exists := seen[app]; exists {
				continue
			}
			seen[app] = struct{}{}
			apps = append(apps, app)
		}
	}
	sort.Strings(apps)
	return apps
}

// consumerMatchesService keeps driver and endpoint-affinity joins exact across shared services.
func consumerMatchesService(consumer project.EffectiveResourceConsumer, requirement project.ServiceRequirement) bool {
	definition, ok := project.ResourceDefinitionByKey(consumer.Resource)
	if !ok {
		return false
	}
	driver, ok := definition.Driver(consumer.Driver)
	return ok && driver.Service == requirement.Key && consumer.EndpointAffinity == requirement.EndpointAffinity
}

// consumerApp extracts the stable App prefix from a resource consumer identity.
func consumerApp(consumer string) string {
	if index := strings.IndexByte(consumer, ':'); index > 0 {
		return consumer[:index]
	}
	return project.DefaultAppName
}

// serviceOwner maps GoForj lifecycle state onto descriptor ownership.
func serviceOwner(state project.ServiceState) string {
	switch state {
	case project.ServiceStateActiveLocal, project.ServiceStateLocalRequestedUnused:
		return "compose"
	case project.ServiceStateAvailableLocal:
		return "available"
	default:
		return "external"
	}
}

// serviceKind chooses a resource category without collapsing distinct shared endpoints.
func serviceKind(requirement project.ServiceRequirement, consumers []project.EffectiveResourceConsumer) string {
	kinds := map[string]struct{}{}
	for _, consumer := range consumers {
		if consumer.Consumer != "" && !slices.Contains(requirement.ActiveConsumers, consumer.Consumer) {
			continue
		}
		if !consumerMatchesService(consumer, requirement) {
			continue
		}
		kinds[resourceKind(consumer.Resource)] = struct{}{}
	}
	if len(kinds) == 1 {
		for kind := range kinds {
			return kind
		}
	}
	if len(kinds) > 1 {
		return "shared"
	}
	return resourceKind(serviceResource(requirement.Key))
}

// serviceDriver returns a catalog driver name without exposing endpoint configuration.
func serviceDriver(requirement project.ServiceRequirement, consumers []project.EffectiveResourceConsumer) string {
	for _, consumer := range consumers {
		if consumerMatchesService(consumer, requirement) {
			return consumer.Driver
		}
	}
	for _, definition := range project.ResourceCatalog() {
		for _, driver := range definition.Drivers {
			if driver.Service == requirement.Key {
				return driver.Name
			}
		}
	}
	return "service"
}

// resourceKind keeps descriptor categories stable across catalog labels.
func resourceKind(resource project.ResourceKey) string {
	switch resource {
	case project.ResourceDatabase:
		return "database"
	case project.ResourceCache:
		return "cache"
	case project.ResourceQueue:
		return "queue"
	case project.ResourceEvents:
		return "events"
	case project.ResourceStorage:
		return "storage"
	case project.ResourceMail:
		return "mail"
	default:
		return "service"
	}
}

// serviceResource finds the first catalog resource that publishes a service key.
func serviceResource(key project.ServiceKey) project.ResourceKey {
	for _, definition := range project.ResourceCatalog() {
		for _, driver := range definition.Drivers {
			if driver.Service == key {
				return definition.Key
			}
		}
	}
	return ""
}

// serviceEndpoints returns only cataloged native ports and never copies environment values.
func serviceEndpoints(key project.ServiceKey, owner string, requirementID string) []ServiceEndpoint {
	protocol := "tcp"
	port := 0
	switch key {
	case project.ServiceMySQL, project.ServiceCacheMySQL, project.ServiceQueueMySQL:
		port = 3306
	case project.ServicePostgres, project.ServiceCachePostgres, project.ServiceQueuePostgres:
		port = 5432
	case project.ServiceRedis:
		port = 6379
	case project.ServiceCacheMemcached:
		port = 11211
	case project.ServiceCacheDynamoDB:
		protocol, port = "http", 8000
	case project.ServiceCacheNATS, project.ServiceQueueNATS, project.ServiceEventsNATS:
		port = 4222
	case project.ServiceQueueSQS:
		protocol, port = "http", 9324
	case project.ServiceQueueRabbitMQ:
		port = 5672
	case project.ServiceEventsKafka:
		port = 9092
	case project.ServiceEventsGCPPubSub:
		protocol, port = "http", 8085
	case project.ServiceStorageFTP:
		port = 21
	case project.ServiceStorageSFTP:
		port = 22
	case project.ServiceStorageS3:
		protocol, port = "http", 9000
	case project.ServiceStorageGCS, project.ServiceStorageDropbox, project.ServiceStorageRclone,
		project.ServiceMailResend, project.ServiceMailPostmark, project.ServiceMailMailgun,
		project.ServiceMailSendGrid, project.ServiceMailSES:
		protocol, port = "https", 443
	case project.ServiceMailSMTP:
		port = 1025
	}
	if port == 0 {
		return nil
	}
	visibility := "private"
	if owner == "compose" {
		visibility = "host"
	}
	return []ServiceEndpoint{{
		ID:         requirementID + ".endpoint." + protocol,
		Protocol:   protocol,
		NativePort: port,
		Visibility: visibility,
	}}
}

// serviceIdentifier keeps stable descriptor IDs within the parser's token grammar.
func serviceIdentifier(value string) string {
	var builder strings.Builder
	for _, character := range strings.ToLower(value) {
		if character >= 'a' && character <= 'z' || character >= '0' && character <= '9' {
			builder.WriteRune(character)
			continue
		}
		if builder.Len() > 0 {
			builder.WriteByte('.')
		}
	}
	return strings.Trim(builder.String(), ".")
}

// Apps preserves generated runtime ordering while making every array explicit in JSON.
func Apps(config *project.Config, source []project.App) []App {
	apps := make([]App, 0, len(source))
	for index, app := range source {
		app = projectlayout.NormalizeApp(app)
		components := AppComponents(config, app.Name)
		runtimes := make([]Runtime, 0, 1)
		if components.WebAPI || components.WebUI {
			runtimes = append(runtimes, Runtime{
				ID:            "http",
				Kind:          "http",
				DefaultPort:   3000 + index,
				PublicURL:     true,
				ReadinessPath: "/-/ready",
			})
		}
		apps = append(apps, App{
			ID:         app.Name,
			Name:       app.Name,
			Entrypoint: app.Entrypoint,
			Runtimes:   runtimes,
		})
	}
	return apps
}

// AppComponents preserves the default App's project-wide component selection.
func AppComponents(config *project.Config, name string) project.Components {
	if name == "" || name == project.DefaultAppName {
		return config.Render.Components.WithResolvedDependencies()
	}
	appConfig, ok := config.Apps[name]
	if !ok {
		return config.Render.Components.WithResolvedDependencies()
	}
	return project.NormalizeConfiguredAppComponents(config, appConfig.Components)
}
