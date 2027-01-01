package resourceenv

import (
	"crypto/sha256"
	"fmt"
	"net/url"
	"sort"
	"strings"

	"goforj.dev/str/v3"

	"github.com/joho/godotenv"
	"goforj.dev/project"
)

// resourceConsumerResolver keeps the project-wide inputs together because every App scope must use the same plan and service placement policy.
type resourceConsumerResolver struct {
	values                map[string]string
	rawValues             map[string]string
	appPrefixes           []string
	appResourceComponents map[string]project.Components
	plan                  project.ResourcePlan
	projectComponents     project.Components
	projectDatabaseDriver string
}

// resourceConsumerScope describes the App-local component and environment overlay evaluated against the project-wide resource plan.
type resourceConsumerScope struct {
	app        resourceAppPrefix
	components project.Components
}

// resourceConnection identifies one root or named connection without repeatedly passing its catalog metadata and name separately.
type resourceConnection struct {
	definition project.ResourceDefinition
	name       string
}

// resourceConnectionSelection couples a connection with the driver selected for its current App scope.
type resourceConnectionSelection struct {
	connection resourceConnection
	driverName string
}

// resourceEndpointResolution keeps endpoint identity and local ownership coupled so callers cannot accidentally discard one half of the placement decision.
type resourceEndpointResolution struct {
	affinity string
	local    bool
}

// ResolveConsumers applies configured, Dev, and optional conventional App inventories to resource discovery.
func ResolveConsumers(source []byte, plan project.ResourcePlan, projectComponents project.Components, config *project.Config, knownAppNames ...string) ([]project.EffectiveResourceConsumer, error) {
	parsed, err := godotenv.UnmarshalBytes(source)
	if err != nil {
		return nil, fmt.Errorf("parse effective resource environment: %w", err)
	}
	return Environment(parsed).ResolveConsumers(plan, projectComponents, config, knownAppNames...)
}

// ResolveConsumers uses the same expanded assignments as the generated App.
func (env Environment) ResolveConsumers(plan project.ResourcePlan, projectComponents project.Components, config *project.Config, knownAppNames ...string) ([]project.EffectiveResourceConsumer, error) {
	defaultComponents := projectComponents
	appNames := KnownAppNames(config, knownAppNames...)
	appComponents := make(map[string]project.Components, len(appNames))
	if config != nil {
		defaultComponents = config.Render.Components.WithResolvedDependencies()
		for configuredName, appConfig := range config.Apps {
			name := str.Of(configuredName).TrimSpace().ToLower().String()
			if name == "" || name == project.DefaultAppName {
				continue
			}
			appComponents[name] = project.NormalizeConfiguredAppComponents(config, appConfig.Components)
		}
	}
	resolver := newResourceConsumerResolver(env, plan, projectComponents)
	return resolver.resolve(defaultComponents, appNames, appComponents)
}

// newResourceConsumerResolver keeps exact values alongside normalized driver names.
func newResourceConsumerResolver(parsed Environment, plan project.ResourcePlan, projectComponents project.Components) resourceConsumerResolver {
	values := make(map[string]string, len(parsed))
	rawValues := make(map[string]string, len(parsed))
	for key, value := range parsed {
		key = strings.ToUpper(strings.TrimSpace(key))
		values[key] = strings.TrimSpace(value)
		rawValues[key] = value
	}
	databaseSelection, _ := plan.Selection(project.ResourceDatabase)
	return resourceConsumerResolver{
		values:                values,
		rawValues:             rawValues,
		plan:                  plan,
		projectComponents:     projectComponents,
		projectDatabaseDriver: databaseSelection.Active,
	}
}

// resolve keeps applicability App-local while retaining project-wide service placement.
func (resolver resourceConsumerResolver) resolve(defaultComponents project.Components, appNames []string, appComponents map[string]project.Components) ([]project.EffectiveResourceConsumer, error) {
	resolver.appResourceComponents = map[string]project.Components{}
	// Known App ownership is established before legacy environment evidence can infer additional scopes.
	for _, app := range resourceAppPrefixes(nil, appNames, resolver.projectComponents, nil) {
		resolver.appPrefixes = append(resolver.appPrefixes, app.prefix)
		components, ok := appComponents[app.name]
		if !ok {
			components = defaultComponents
		}
		resolver.appResourceComponents[app.prefix] = components
	}
	appPrefixes := resourceAppPrefixes(resolver.values, appNames, resolver.projectComponents, resolver.appResourceComponents)
	consumers := []project.EffectiveResourceConsumer{}
	seen := map[string]bool{}

	defaultScope := resourceConsumerScope{components: defaultComponents}
	resolved, err := resolver.resolveScope(defaultScope)
	if err != nil {
		return nil, err
	}
	for _, consumer := range resolved {
		consumers = appendEffectiveResourceConsumer(consumers, seen, consumer)
	}
	for _, app := range appPrefixes {
		scopeComponents, ok := appComponents[app.name]
		if !ok {
			// Unconfigured Apps inherit default resources, but Feature participation requires a known App.
			scopeComponents = defaultComponents
			scopeComponents.Feature = resolver.appResourceComponents[app.prefix].Feature
			scopeComponents.Notification = resolver.appResourceComponents[app.prefix].Notification
		}
		resolved, err := resolver.resolveScope(resourceConsumerScope{app: app, components: scopeComponents})
		if err != nil {
			return nil, err
		}
		for _, consumer := range resolved {
			consumers = appendEffectiveResourceConsumer(consumers, seen, consumer)
		}
	}
	return consumers, nil
}

// resolveScope evaluates only resources enabled for one App while using the shared project plan to determine supported drivers.
func (resolver resourceConsumerResolver) resolveScope(scope resourceConsumerScope) ([]project.EffectiveResourceConsumer, error) {
	consumers := []project.EffectiveResourceConsumer{}
	for _, definition := range project.ResourceCatalog() {
		if !definition.AppliesTo(scope.components) {
			continue
		}
		selection, ok := resolver.plan.Selection(definition.Key)
		if !ok {
			continue
		}

		rootConnection := resourceConnection{definition: definition}
		rootDriver := resolver.effectiveDriver(scope, rootConnection, selection.Active)
		consumer, err := resolver.resolveConsumer(scope, resourceConnectionSelection{
			connection: rootConnection,
			driverName: rootDriver,
		})
		if err != nil {
			return nil, err
		}
		consumers = append(consumers, consumer)

		namedDrivers := resolver.namedDrivers(scope, rootConnection, rootDriver)
		names := make([]string, 0, len(namedDrivers))
		for name := range namedDrivers {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			consumer, err := resolver.resolveConsumer(scope, resourceConnectionSelection{
				connection: resourceConnection{
					definition: definition,
					name:       name,
				},
				driverName: namedDrivers[name],
			})
			if err != nil {
				return nil, err
			}
			consumers = append(consumers, consumer)
		}
	}
	return consumers, nil
}

// resourceAppPrefix links a normalized App identity to the uppercase prefix used by generated environment overlays.
type resourceAppPrefix struct {
	name   string
	prefix string
}

// KnownAppNames returns normalized additional App identities from configuration, Dev inventory, and supplied conventional names.
func KnownAppNames(config *project.Config, suppliedNames ...string) []string {
	seen := map[string]bool{}
	add := func(name string) {
		name = str.Of(name).TrimSpace().ToLower().String()
		if name != "" && name != project.DefaultAppName {
			seen[name] = true
		}
	}
	if config != nil {
		for name := range config.Apps {
			add(name)
		}
		for name := range config.Dev.Apps {
			add(name)
		}
		for name := range config.Dev.Run {
			add(name)
		}
	}
	for _, name := range suppliedNames {
		add(name)
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// resourceEnvironmentAssignments parses final dotenv assignments using the renderer's existing precedence rules.
func resourceEnvironmentAssignments(source []byte) (map[string]string, error) {
	parsed, err := godotenv.Unmarshal(string(source))
	if err != nil {
		return nil, err
	}
	values := map[string]string{}
	for key, value := range parsed {
		values[str.Of(key).TrimSpace().ToUpper().String()] = strings.TrimSpace(value)
	}
	return values, nil
}

// resourceAppPrefixes combines known Apps with legacy environment evidence while protecting enabled known App resources.
func resourceAppPrefixes(values map[string]string, appNames []string, components project.Components, appComponents map[string]project.Components) []resourceAppPrefix {
	prefixNames := map[string]string{}
	for _, appName := range appNames {
		appName = str.Of(appName).TrimSpace().ToLower().String()
		if appName == "" || appName == project.DefaultAppName {
			continue
		}
		if prefix := project.AppEnvironmentPrefix(appName); prefix != "" {
			prefixNames[prefix] = appName
		}
	}
	knownPrefixes := make([]string, 0, len(prefixNames))
	for prefix := range prefixNames {
		knownPrefixes = append(knownPrefixes, prefix)
	}
	for key := range values {
		owner := project.AppResourceKeyOwner(key, knownPrefixes)
		if owner != "" {
			owned := false
			for _, definition := range project.ResourceCatalog() {
				if definition.AppliesTo(appComponents[owner]) && strings.HasPrefix(key, owner+"_"+definition.EnvironmentPrefix+"_") {
					owned = true
					break
				}
			}
			if owned {
				continue
			}
		}
		markerIndex := -1
		var markerDefinition project.ResourceDefinition
		for _, definition := range project.ResourceCatalog() {
			// Feature scopes require known Apps; disabled Notification and Search markers preserve legacy App names.
			if definition.Key == project.ResourceFeature || (definition.Key == project.ResourceNotification && !components.Notification) || (definition.Key == project.ResourceSearch && !components.Search) {
				continue
			}
			marker := "_" + definition.EnvironmentPrefix + "_"
			index := strings.Index(key, marker)
			// Notification and Search markers inside known App names cannot shorten their legacy resource scopes.
			if (definition.Key == project.ResourceNotification || definition.Key == project.ResourceSearch) && owner != "" && index < len(owner) {
				continue
			}
			if index > 0 && (markerIndex < 0 || index < markerIndex) {
				markerIndex = index
				markerDefinition = definition
			}
		}
		if markerIndex <= 0 || !resourceAppPrefixEvidence(key[markerIndex+1:], markerDefinition) {
			continue
		}
		prefix := key[:markerIndex]
		if _, exists := prefixNames[prefix]; exists {
			continue
		}
		if resourceFirstAppPrefix(prefix, components) {
			continue
		}
		prefixNames[prefix] = str.Of(prefix).ReplaceAll("_", "-").ToLower().String()
	}
	prefixes := make([]resourceAppPrefix, 0, len(prefixNames))
	for prefix, name := range prefixNames {
		prefixes = append(prefixes, resourceAppPrefix{name: name, prefix: prefix})
	}
	sort.Slice(prefixes, func(left, right int) bool { return prefixes[left].prefix < prefixes[right].prefix })
	return prefixes
}

// resourceFirstAppPrefix reserves legacy namespaces and App-aware defaults enabled by any participating App.
func resourceFirstAppPrefix(prefix string, components project.Components) bool {
	for _, definition := range project.ResourceCatalog() {
		if (definition.Key == project.ResourceFeature && !components.Feature) || (definition.Key == project.ResourceNotification && !components.Notification) || (definition.Key == project.ResourceSearch && !components.Search) {
			continue
		}
		resourcePrefix := definition.EnvironmentPrefix
		if prefix == resourcePrefix || strings.HasPrefix(prefix, resourcePrefix+"_") {
			return true
		}
	}
	return false
}

// resourceAppPrefixEvidence limits inference to keys that can change a resource's driver or endpoint topology.
func resourceAppPrefixEvidence(key string, definition project.ResourceDefinition) bool {
	resourcePrefix := definition.EnvironmentPrefix + "_"
	if !strings.HasPrefix(key, resourcePrefix) {
		return false
	}
	suffix := strings.TrimPrefix(key, resourcePrefix)
	if suffix == "DRIVER" || suffix == "SUPPORTED_DRIVERS" || strings.HasSuffix(suffix, "_DRIVER") {
		return true
	}
	for _, endpoint := range definitionEndpointEnvironment(definition) {
		endpointSuffix := str.Of(endpoint.Key).ToUpper().TrimPrefix(resourcePrefix).String()
		if endpointSuffix != "" && (suffix == endpointSuffix || strings.HasSuffix(suffix, "_"+endpointSuffix)) {
			return true
		}
	}
	switch definition.Key {
	case project.ResourceDatabase:
		return resourceSuffixMatches(suffix, "DSN", "HOST", "PORT")
	case project.ResourceCache, project.ResourceQueue, project.ResourceEvents, project.ResourceStorage:
		return resourceSuffixMatches(suffix, "ADDR")
	default:
		return false
	}
}

// definitionEndpointEnvironment returns metadata used for topology without changing rendered placeholder policy.
func definitionEndpointEnvironment(definition project.ResourceDefinition) []project.DriverEnvironmentPlaceholder {
	endpoints := []project.DriverEnvironmentPlaceholder{}
	for _, driver := range definition.Drivers {
		endpoints = append(endpoints, driver.EndpointEnvironment...)
		endpoints = append(endpoints, driver.Environment...)
	}
	return endpoints
}

// resourceSuffixMatches recognizes root and named endpoint keys without accepting unrelated feature flags.
func resourceSuffixMatches(value string, suffixes ...string) bool {
	for _, suffix := range suffixes {
		if value == suffix || strings.HasSuffix(value, "_"+suffix) {
			return true
		}
	}
	return false
}

// namedDrivers resolves generated and arbitrary named connections through one App overlay.
func (resolver resourceConsumerResolver) namedDrivers(scope resourceConsumerScope, root resourceConnection, rootDriver string) map[string]string {
	definition := root.definition
	resource := definition.Key
	drivers := map[string]string{}
	for _, named := range resolver.plan.GeneratedNamedSelections(scope.components) {
		if named.Resource != resource {
			continue
		}
		if ((resource == project.ResourceFeature || resource == project.ResourceNotification || resource == project.ResourceSearch) && project.AppResourceKeyOwner(named.EnvironmentKey, resolver.appPrefixes) != "") || resolver.enabledAppResourceOwns(named.EnvironmentKey) {
			continue
		}
		fallback := named.Active
		if value, set := resolver.overlayValue(scope, named.EnvironmentKey); set && strings.TrimSpace(value) != "" {
			fallback = value
		}
		drivers[strings.ToLower(named.Name)] = str.Of(fallback).TrimSpace().ToLower().String()
	}

	prefix := definition.EnvironmentPrefix + "_"
	appMarker := ""
	if scope.app.prefix != "" {
		appMarker = scope.app.prefix + "_"
	}
	for key := range resolver.values {
		owner := project.AppResourceKeyOwner(key, resolver.appPrefixes)
		appAware := resource == project.ResourceFeature || resource == project.ResourceNotification || resource == project.ResourceSearch
		if (appAware && owner != "" && owner != scope.app.prefix) || (!appAware && resolver.enabledAppResourceOwns(key)) {
			continue
		}
		baseKey := key
		if appMarker != "" && strings.HasPrefix(baseKey, appMarker) {
			baseKey = strings.TrimPrefix(baseKey, appMarker)
		} else if appMarker != "" && !strings.HasPrefix(baseKey, prefix) {
			continue
		}
		if !strings.HasPrefix(baseKey, prefix) {
			continue
		}
		if !strings.HasSuffix(baseKey, "_DRIVER") {
			name, namedScope := namedResourceSettingScope(baseKey, resource)
			if namedScope {
				if _, exists := drivers[name]; !exists {
					drivers[name] = definition.NamedDriverDefault(rootDriver)
				}
			}
			continue
		}
		scopedKey := strings.TrimPrefix(baseKey, prefix)
		if scopedKey == "DRIVER" {
			continue
		}
		name := strings.TrimSuffix(scopedKey, "_DRIVER")
		if name == "" {
			continue
		}
		driverKey := prefix + name + "_DRIVER"
		driver, set := resolver.overlayValue(scope, driverKey)
		if !set || strings.TrimSpace(driver) == "" {
			driver = definition.NamedDriverDefault(rootDriver)
		}
		if resource == project.ResourceFeature || resource == project.ResourceNotification {
			driver = resolver.rawScopedDriver(scope, driverKey, definition.DefaultDriver)
		}
		if resource == project.ResourceSearch {
			driver = resolver.searchScopedDriver(scope, strings.ToLower(name), definition.DefaultDriver)
		}

		drivers[strings.ToLower(name)] = str.Of(driver).TrimSpace().ToLower().String()
	}
	return drivers
}

// namedResourceSettingScope recognizes declarations that select a named resource without an explicit driver.
func namedResourceSettingScope(key string, resource project.ResourceKey) (string, bool) {
	definition, ok := project.ResourceDefinitionByKey(resource)
	if !ok {
		return "", false
	}
	resourcePrefix := definition.EnvironmentPrefix + "_"
	scopedKey := strings.TrimPrefix(key, resourcePrefix)
	for _, suffix := range resourceSettingSuffixes(definition) {
		marker := "_" + suffix
		if !strings.HasSuffix(scopedKey, marker) {
			continue
		}
		name := strings.TrimSuffix(scopedKey, marker)
		if name != "" {
			return strings.ToLower(name), true
		}
	}
	return "", false
}

// resourceSettingSuffixes retains endpoint discovery and includes native evaluator configuration declarations.
func resourceSettingSuffixes(definition project.ResourceDefinition) []string {
	suffixes := []string{}
	seen := map[string]bool{}
	add := func(suffix string) {
		suffix = str.Of(suffix).TrimSpace().ToUpper().String()
		if suffix == "" || seen[suffix] {
			return
		}
		seen[suffix] = true
		suffixes = append(suffixes, suffix)
	}
	resourcePrefix := definition.EnvironmentPrefix + "_"
	for _, endpoint := range definitionEndpointEnvironment(definition) {
		add(str.Of(endpoint.Key).ToUpper().TrimPrefix(resourcePrefix).String())
	}
	switch definition.Key {
	case project.ResourceFeature:
		add("DOCUMENT")
		add("PATH")
		add("REFRESH_INTERVAL")
		add("INITIALIZATION_TIMEOUT")
	case project.ResourceDatabase:
		add("DSN")
		add("HOST")
		add("PORT")
	case project.ResourceCache, project.ResourceQueue, project.ResourceEvents, project.ResourceStorage:
		add("ADDR")
	case project.ResourceSearch:
		add("PATH")
		add("API_KEY")
		add("PREFIX")
	}
	sort.SliceStable(suffixes, func(left, right int) bool {
		return len(suffixes[left]) > len(suffixes[right])
	})
	return suffixes
}

// effectiveDriver applies App overlay semantics before falling back to the generator's empty-driver default.
func (resolver resourceConsumerResolver) effectiveDriver(scope resourceConsumerScope, connection resourceConnection, fallback string) string {
	if connection.definition.Key == project.ResourceSearch {
		return resolver.searchScopedDriver(scope, connection.name, connection.definition.DefaultDriver)
	}
	key := connection.definition.EnvironmentPrefix
	if connection.name != "" {
		key += "_" + strings.ToUpper(connection.name)
	}
	key += "_DRIVER"
	if connection.definition.Key == project.ResourceFeature || connection.definition.Key == project.ResourceNotification {
		return resolver.rawScopedDriver(scope, key, connection.definition.DefaultDriver)
	}
	value, set := resolver.overlayValue(scope, key)
	if !set {
		return str.Of(fallback).TrimSpace().ToLower().String()
	}
	value = str.Of(value).TrimSpace().ToLower().String()
	if value != "" {
		return value
	}
	if scope.app.prefix != "" && connection.name == "" {
		return connection.definition.DefaultDriver
	}
	return connection.definition.NamedDriverDefault(fallback)
}

// searchScopedDriver mirrors Search's App-root defaults followed by explicit global and App named selections.
func (resolver resourceConsumerResolver) searchScopedDriver(scope resourceConsumerScope, name, fallback string) string {
	normalize := func(value, inherited string) string {
		value = strings.ToLower(strings.TrimSpace(value))
		if value == "" {
			return inherited
		}
		return value
	}
	root := normalize(resolver.rawValues["SEARCH_DRIVER"], fallback)
	appRoot := root
	if scope.app.prefix != "" {
		key := scope.app.prefix + "_SEARCH_DRIVER"
		if value, set := resolver.rawValues[key]; set && project.AppResourceKeyOwner(key, resolver.appPrefixes) == scope.app.prefix {
			appRoot = normalize(value, fallback)
		}
	}
	if name == "" {
		return appRoot
	}
	driver := appRoot
	key := "SEARCH_" + strings.ToUpper(name) + "_DRIVER"
	if value, set := resolver.rawValues[key]; set && project.AppResourceKeyOwner(key, resolver.appPrefixes) == "" {
		driver = normalize(value, root)
	}
	appKey := scope.app.prefix + "_" + key
	if scope.app.prefix != "" {
		if value, set := resolver.rawValues[appKey]; set && project.AppResourceKeyOwner(appKey, resolver.appPrefixes) == scope.app.prefix {
			driver = normalize(value, appRoot)
		}
	}
	return driver
}

// rawScopedDriver preserves raw empty-value inheritance for resources whose App resolvers fall back before normalization.
func (resolver resourceConsumerResolver) rawScopedDriver(scope resourceConsumerScope, key, fallback string) string {
	value := fallback
	if project.AppResourceKeyOwner(key, resolver.appPrefixes) == "" {
		if base := resolver.rawValues[key]; base != "" {
			value = base
		}
	}
	appKey := scope.app.prefix + "_" + key
	if scope.app.prefix != "" && project.AppResourceKeyOwner(appKey, resolver.appPrefixes) == scope.app.prefix {
		if overlay := resolver.rawValues[appKey]; overlay != "" {
			value = overlay
		}
	}
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return fallback
	}
	return value
}

// resolveConsumer derives catalog service metadata and a credential-safe endpoint identity for one App-local connection.
func (resolver resourceConsumerResolver) resolveConsumer(scope resourceConsumerScope, selection resourceConnectionSelection) (project.EffectiveResourceConsumer, error) {
	connection := selection.connection
	consumerName := connection.consumerName(scope)
	driverName := project.CanonicalResourceDriver(connection.definition.Key, selection.driverName)
	driver, ok := connection.definition.Driver(driverName)
	if !ok {
		return project.EffectiveResourceConsumer{}, fmt.Errorf("effective consumer %s selects unknown %s driver %q", consumerName, connection.definition.Label, driverName)
	}
	endpoint, err := resolver.resolveEndpoint(scope, connection, driver)
	if err != nil {
		return project.EffectiveResourceConsumer{}, fmt.Errorf("effective consumer %s: %w", consumerName, err)
	}
	return project.EffectiveResourceConsumer{
		Resource:         connection.definition.Key,
		Consumer:         consumerName,
		Driver:           driver.Name,
		EndpointAffinity: endpoint.affinity,
		LocalService:     endpoint.local,
	}, nil
}

// resolveEndpoint mirrors endpoint fallback without exposing credentials in service plans.
func (resolver resourceConsumerResolver) resolveEndpoint(scope resourceConsumerScope, connection resourceConnection, driver project.DriverDefinition) (resourceEndpointResolution, error) {
	resource := connection.definition.Key
	if driver.Service == "" {
		return resourceEndpointResolution{}, nil
	}
	if driver.Service == project.ServiceRedis {
		addr := resolver.scopedValue(scope, connection, "ADDR")
		if addr == "" && resource == project.ResourceQueue && connection.name != "" {
			rootConnection := connection
			rootConnection.name = ""
			addr = resolver.scopedValue(scope, rootConnection, "ADDR")
		}
		if addr == "" {
			host, _ := resolver.overlayValue(scope, "REDIS_HOST")
			port, _ := resolver.overlayValue(scope, "REDIS_PORT")
			if strings.TrimSpace(host) == "" {
				host = "redis"
			}
			if strings.TrimSpace(port) == "" {
				port = "6379"
			}
			addr = strings.TrimSpace(host) + ":" + strings.TrimSpace(port)
		}
		addr = str.Of(addr).TrimSpace().ToLower().String()
		if resolver.projectComponents.Docker && addr == "redis:6379" {
			return resourceEndpointResolution{local: true}, nil
		}
		return resourceEndpointResolution{affinity: opaqueEndpointAffinity(driver.Service, []string{"addr=" + addr})}, nil
	}
	if driver.Service == project.ServiceStorageS3 {
		return resolver.resolveS3Endpoint(scope, connection, driver)
	}
	if endpoint, handled := resolver.resolveDeveloperServiceEndpoint(scope, connection, driver); handled {
		return endpoint, nil
	}

	if resource == project.ResourceDatabase {
		return resolver.resolveDatabaseEndpoint(scope, connection, driver)
	}

	if driver.Service == project.ServiceMailSMTP {
		host := resolver.scopedValue(scope, connection, "SMTP_HOST")
		port := resolver.scopedValue(scope, connection, "SMTP_PORT")
		if host == "" {
			host = "localhost"
			if resolver.projectComponents.Docker {
				host = "mailpit"
			}
		}
		if port == "" {
			port = "1025"
		}
		endpoint := str.Of(host).TrimSpace().ToLower().String() + ":" + strings.TrimSpace(port)
		if resolver.projectComponents.Docker && endpoint == "mailpit:1025" {
			return resourceEndpointResolution{local: true}, nil
		}
		return resourceEndpointResolution{affinity: opaqueEndpointAffinity(driver.Service, []string{"addr=" + endpoint})}, nil
	}

	parts := []string{}
	for _, placeholder := range driver.Environment {
		rootPrefix := connection.definition.EnvironmentPrefix + "_"
		suffix := str.Of(placeholder.Key).ToUpper().TrimPrefix(rootPrefix).String()
		if suffix == "" || strings.Contains(suffix, "PASSWORD") || strings.Contains(suffix, "SECRET") || strings.Contains(suffix, "TOKEN") || strings.Contains(suffix, "KEY") {
			continue
		}
		if value := resolver.scopedValue(scope, connection, suffix); value != "" {
			parts = append(parts, suffix+"="+value)
		}
	}
	if len(parts) == 0 {
		return resourceEndpointResolution{}, nil
	}
	sort.Strings(parts)
	return resourceEndpointResolution{affinity: opaqueEndpointAffinity(driver.Service, parts)}, nil
}

// resolveDeveloperServiceEndpoint recognizes exact catalog network identities without capturing neighboring external endpoints.
func (resolver resourceConsumerResolver) resolveDeveloperServiceEndpoint(scope resourceConsumerScope, connection resourceConnection, driver project.DriverDefinition) (resourceEndpointResolution, bool) {
	localAddress := func(value string, want string) resourceEndpointResolution {
		value = str.Of(value).TrimSpace().ToLower().String()
		if resolver.projectComponents.Docker && value == want {
			return resourceEndpointResolution{local: true}
		}
		if value == "" {
			value = "provider-default"
		}
		return resourceEndpointResolution{affinity: opaqueEndpointAffinity(driver.Service, []string{"endpoint=" + value})}
	}
	localURL := func(value string, scheme string, host string, port string) resourceEndpointResolution {
		value = strings.TrimSpace(value)
		parsed, err := url.Parse(value)
		if err == nil && resolver.projectComponents.Docker && strings.EqualFold(parsed.Scheme, scheme) &&
			strings.EqualFold(parsed.Hostname(), host) && parsed.Port() == port && parsed.RawQuery == "" && parsed.Fragment == "" &&
			(parsed.Path == "" || parsed.Path == "/") {
			return resourceEndpointResolution{local: true}
		}
		if value == "" {
			value = "provider-default"
		} else if err == nil {
			parsed.User = nil
			value = parsed.String()
		} else {
			value = "invalid-url"
		}
		return resourceEndpointResolution{affinity: opaqueEndpointAffinity(driver.Service, []string{"endpoint=" + value})}
	}

	switch driver.Service {
	case project.ServiceCacheMemcached:
		return localAddress(resolver.scopedValue(scope, connection, "ADDRESSES"), "memcached:11211"), true
	case project.ServiceCacheDynamoDB:
		return localURL(resolver.scopedValue(scope, connection, "ENDPOINT"), "http", "dynamodb", "8000"), true
	case project.ServiceCacheNATS, project.ServiceQueueNATS, project.ServiceEventsNATS:
		return localURL(resolver.scopedValue(scope, connection, "URL"), "nats", "nats", "4222"), true
	case project.ServiceQueueSQS:
		return localURL(resolver.scopedValue(scope, connection, "ENDPOINT"), "http", "elasticmq", "9324"), true
	case project.ServiceQueueRabbitMQ:
		return localURL(resolver.scopedValue(scope, connection, "URL"), "amqp", "rabbitmq", "5672"), true
	case project.ServiceEventsKafka:
		return localAddress(resolver.scopedValue(scope, connection, "BROKERS"), "redpanda:9092"), true
	case project.ServiceEventsGCPPubSub:
		return localAddress(resolver.scopedValue(scope, connection, "URI"), "gcppubsub:8085"), true
	default:
		return resourceEndpointResolution{}, false
	}
}

// resolveS3Endpoint recognizes only the generated RustFS address as local while preserving opaque external affinity.
func (resolver resourceConsumerResolver) resolveS3Endpoint(scope resourceConsumerScope, connection resourceConnection, driver project.DriverDefinition) (resourceEndpointResolution, error) {
	endpoint := strings.TrimSpace(resolver.scopedValue(scope, connection, "ENDPOINT"))
	if resolver.projectComponents.Docker && isGeneratedRustFSEndpoint(endpoint) {
		return resourceEndpointResolution{local: true}, nil
	}
	if endpoint == "" {
		// An empty SDK endpoint means the provider default, not the generated RustFS network identity.
		endpoint = "provider-default"
	}
	return resourceEndpointResolution{affinity: opaqueEndpointAffinity(driver.Service, []string{"endpoint=" + endpoint})}, nil
}

// isGeneratedRustFSEndpoint limits local ownership to the exact Compose network identity without capturing owner endpoints.
func isGeneratedRustFSEndpoint(endpoint string) bool {
	parsed, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || !strings.EqualFold(parsed.Scheme, "http") || !strings.EqualFold(parsed.Hostname(), "rustfs") {
		return false
	}
	if parsed.Port() != "9000" {
		return false
	}
	return parsed.User == nil && (parsed.Path == "" || parsed.Path == "/") && parsed.RawQuery == "" && parsed.Fragment == ""
}

// resolveDatabaseEndpoint keeps Compose ownership tied to the root selected database engine.
func (resolver resourceConsumerResolver) resolveDatabaseEndpoint(scope resourceConsumerScope, connection resourceConnection, driver project.DriverDefinition) (resourceEndpointResolution, error) {
	defaultPort := "3306"
	if driver.Service == project.ServicePostgres {
		defaultPort = "5432"
	}
	localService := databaseDriverService(resolver.projectDatabaseDriver)
	sameLocalEngine := resolver.projectComponents.Docker && driver.Service == localService
	rootConsumer := scope.app.prefix == "" && connection.name == ""
	if sameLocalEngine && rootConsumer {
		return resourceEndpointResolution{local: true}, nil
	}

	dsn, dsnSet := resolver.concreteDatabaseEndpointValue(scope, connection, "DSN")
	host, hostSet := resolver.concreteDatabaseEndpointValue(scope, connection, "HOST")
	if sameLocalEngine && !dsnSet && !hostSet {
		return resourceEndpointResolution{local: true}, nil
	}
	if resolver.projectComponents.Docker && !rootConsumer && driver.Service != localService && !dsnSet && !hostSet {
		return resourceEndpointResolution{}, fmt.Errorf("database driver %s requires an explicit %s or %s because Compose provisions only the root %s database", driver.Name, connection.databaseEndpointKey(scope.app.prefix, "DSN"), connection.databaseEndpointKey(scope.app.prefix, "HOST"), resolver.projectDatabaseDriver)
	}
	if dsnSet {
		return resourceEndpointResolution{affinity: opaqueEndpointAffinity(driver.Service, []string{"dsn=" + dsn})}, nil
	}
	if !hostSet {
		host = resolver.scopedValue(scope, connection, "HOST")
	}
	port, portSet := resolver.concreteDatabaseEndpointValue(scope, connection, "PORT")
	if !portSet && (!rootConsumer || hostSet) {
		port = defaultPort
	}
	if port == "" {
		port = resolver.scopedValue(scope, connection, "PORT")
	}
	if host == "" {
		host = string(driver.Service)
	}
	if port == "" {
		port = defaultPort
	}
	endpoint := str.Of(host).TrimSpace().ToLower().String() + ":" + strings.TrimSpace(port)
	if sameLocalEngine && endpoint == string(driver.Service)+":"+defaultPort {
		return resourceEndpointResolution{local: true}, nil
	}
	return resourceEndpointResolution{affinity: opaqueEndpointAffinity(driver.Service, []string{"addr=" + endpoint})}, nil
}

// databaseDriverService returns the infrastructure identity for a built-in database driver.
func databaseDriverService(driverName string) project.ServiceKey {
	definition, ok := project.ResourceDefinitionByKey(project.ResourceDatabase)
	if !ok {
		return ""
	}
	driver, ok := definition.Driver(driverName)
	if !ok {
		return ""
	}
	return driver.Service
}

// concreteDatabaseEndpointValue reads only endpoint keys owned by the App or named connection being evaluated.
func (resolver resourceConsumerResolver) concreteDatabaseEndpointValue(scope resourceConsumerScope, connection resourceConnection, suffix string) (string, bool) {
	key := connection.databaseEndpointKey("", suffix)
	if scope.app.prefix != "" {
		if value := strings.TrimSpace(resolver.values[connection.databaseEndpointKey(scope.app.prefix, suffix)]); value != "" {
			return value, true
		}
		if connection.name == "" {
			return "", false
		}
	}
	value := strings.TrimSpace(resolver.values[key])
	return value, value != ""
}

// databaseEndpointKey formats a root, named, or App-prefixed database endpoint key for this connection.
func (connection resourceConnection) databaseEndpointKey(appPrefix string, suffix string) string {
	parts := []string{}
	if appPrefix != "" {
		parts = append(parts, strings.ToUpper(appPrefix))
	}
	parts = append(parts, "DB")
	if connection.name != "" {
		parts = append(parts, strings.ToUpper(connection.name))
	}
	parts = append(parts, strings.ToUpper(suffix))
	return strings.Join(parts, "_")
}

// scopedValue reads a root or named key through one App overlay.
func (resolver resourceConsumerResolver) scopedValue(scope resourceConsumerScope, connection resourceConnection, suffix string) string {
	if connection.definition.Key == project.ResourceSearch {
		return resolver.searchScopedValue(scope, connection, suffix)
	}
	key := connection.definition.EnvironmentPrefix
	if connection.name != "" {
		key += "_" + strings.ToUpper(connection.name)
	}
	key += "_" + strings.ToUpper(suffix)
	value, _ := resolver.overlayValue(scope, key)
	return strings.TrimSpace(value)
}

// searchScopedValue applies App root defaults before named overrides while preserving empty-value inheritance.
func (resolver resourceConsumerResolver) searchScopedValue(scope resourceConsumerScope, connection resourceConnection, suffix string) string {
	value := ""
	apply := func(prefix, key string) {
		if project.AppResourceKeyOwner(key, resolver.appPrefixes) == prefix {
			if current := resolver.rawValues[key]; current != "" {
				value = current
			}
		}
	}
	suffix = strings.ToUpper(suffix)
	apply("", "SEARCH_"+suffix)
	if scope.app.prefix != "" {
		apply(scope.app.prefix, scope.app.prefix+"_SEARCH_"+suffix)
	}
	if connection.name != "" {
		key := "SEARCH_" + strings.ToUpper(connection.name) + "_" + suffix
		apply("", key)
		if scope.app.prefix != "" {
			apply(scope.app.prefix, scope.app.prefix+"_"+key)
		}
	}
	return strings.TrimSpace(value)
}

// overlayValue applies runtime overlay precedence, retaining resource-first lookup for legacy managers.
func (resolver resourceConsumerResolver) overlayValue(scope resourceConsumerScope, key string) (string, bool) {
	key = str.Of(key).TrimSpace().ToUpper().String()
	appAware := strings.HasPrefix(key, "FEATURE_") || strings.HasPrefix(key, "NOTIFICATION_") || strings.HasPrefix(key, "SEARCH_")
	if scope.app.prefix != "" {
		appKey := scope.app.prefix + "_" + key
		if (appAware && project.AppResourceKeyOwner(appKey, resolver.appPrefixes) == scope.app.prefix) || (!appAware && !resolver.enabledAppResourceOwns(appKey)) {
			if value, ok := resolver.values[appKey]; ok {
				return value, true
			}
		}
	}
	if (appAware && project.AppResourceKeyOwner(key, resolver.appPrefixes) != "") || (!appAware && resolver.enabledAppResourceOwns(key)) {
		return "", false
	}
	value, ok := resolver.values[key]
	return value, ok
}

// enabledAppResourceOwns protects active App-aware overlays while retaining legacy interpretation for disabled Apps.
func (resolver resourceConsumerResolver) enabledAppResourceOwns(key string) bool {
	owner := project.AppResourceKeyOwner(key, resolver.appPrefixes)
	components := resolver.appResourceComponents[owner]
	return owner != "" && ((components.Search && strings.HasPrefix(key, owner+"_SEARCH_")) || (components.Feature && strings.HasPrefix(key, owner+"_FEATURE_")) || (components.Notification && strings.HasPrefix(key, owner+"_NOTIFICATION_")))
}

// consumerName formats the stable identity shared with the pure service planner.
func (connection resourceConnection) consumerName(scope resourceConsumerScope) string {
	parts := []string{}
	if scope.app.name != "" && scope.app.name != project.DefaultAppName {
		parts = append(parts, strings.ToLower(scope.app.name))
	}
	parts = append(parts, string(connection.definition.Key))
	if connection.name != "" {
		parts = append(parts, strings.ToLower(connection.name))
	}
	return strings.Join(parts, ":")
}

// appendEffectiveResourceConsumer replaces duplicate identities discovered through base and App-specific keys.
func appendEffectiveResourceConsumer(consumers []project.EffectiveResourceConsumer, seen map[string]bool, consumer project.EffectiveResourceConsumer) []project.EffectiveResourceConsumer {
	if seen[consumer.Consumer] {
		for index := range consumers {
			if consumers[index].Consumer == consumer.Consumer {
				consumers[index] = consumer
				return consumers
			}
		}
	}
	seen[consumer.Consumer] = true
	return append(consumers, consumer)
}

// opaqueEndpointAffinity hashes endpoint material so service identity never publishes DSN credentials or account details.
func opaqueEndpointAffinity(service project.ServiceKey, parts []string) string {
	sum := sha256.Sum256([]byte(string(service) + "\x00" + strings.Join(parts, "\x00")))
	return fmt.Sprintf("%s:%x", service, sum[:8])
}
