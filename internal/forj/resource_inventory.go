package forj

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"goforj.dev/internal/generate"
	"goforj.dev/project"
	"goforj.dev/str/v3"
)

// inventoryItem deliberately excludes connection strings, credentials and provider errors.
type inventoryItem struct {
	Default   bool                `json:"is_default"`
	Kind      project.ResourceKey `json:"kind"`
	Name      string              `json:"name"`
	Driver    string              `json:"driver"`
	Backend   string              `json:"backend,omitempty"`
	Source    string              `json:"source"`
	Supported []string            `json:"supported,omitempty"`
	Health    string              `json:"health"`
	Accessor  string              `json:"accessor,omitempty"`
}

// inventoryEnvironment resolves ownership before stripping App prefixes, since an App can itself be named "cache".
func inventoryEnvironment(app project.App, apps []project.App, values map[string]string) (map[string]string, map[string]string) {
	var prefixes []string
	for _, a := range apps {
		prefixes = append(prefixes, project.AppEnvironmentPrefix(a.Name))
	}
	scoped := map[string]string{}
	sources := map[string]string{}
	prefix := project.AppEnvironmentPrefix(app.Name)
	for key, value := range values {
		owner := project.AppResourceKeyOwner(key, prefixes)
		if owner != "" && owner != prefix {
			continue
		}
		base := key
		if owner != "" {
			base = strings.TrimPrefix(key, owner+"_")
		} else if sources[key] != "" {
			continue
		}
		scoped[base] = strings.TrimSpace(value)
		sources[base] = key
	}
	return scoped, sources
}

// inventoryBackend accepts queue identifiers and omits URLs, connection strings and terminal controls.
var inventoryBackend = regexp.MustCompile(`^[[:alnum:]_.-]+$`)

// resourceInventory uses the generator's resource names and driver defaults without opening providers.
func resourceInventory(components project.Components, app project.App, apps []project.App, values map[string]string) []inventoryItem {
	scoped, sources := inventoryEnvironment(app, apps, values)
	names := generate.ResourceNamesInScope(scoped)
	items := []inventoryItem{}
	for _, def := range project.ResourceCatalog() {
		if !def.AppliesTo(components) {
			continue
		}
		root := def.EnvironmentPrefix
		supported := []string{}
		for _, raw := range strings.Split(scoped[root+"_SUPPORTED_DRIVERS"], ",") {
			if driver, ok := def.Driver(raw); ok && !slices.Contains(supported, driver.Name) {
				supported = append(supported, driver.Name)
			}
		}
		defaultName := "default"
		if def.Key == project.ResourceDatabase {
			defaultName = cmp.Or(strings.ToLower(scoped["DB_DEFAULT"]), defaultName)
		}
		// SEARCH_DRIVER supplies defaults for named indexes. It does not create an index.
		instances := names[def.Key]
		if def.Key != project.ResourceSearch {
			children := slices.DeleteFunc(instances, func(n string) bool { return n == "default" })
			instances = append([]string{"default"}, children...)
		}
		for _, name := range instances {
			key := root
			if name != "default" || def.Key == project.ResourceSearch {
				key += "_" + strings.ToUpper(name)
			}
			driver, origin := inventoryDriver(def, components, key, scoped, sources)
			item := inventoryItem{Kind: def.Key, Name: name, Default: name == defaultName, Driver: driver, Source: origin, Supported: supported, Health: "not checked"}
			if def.Key == project.ResourceQueue {
				item.Backend = inventoryQueueName(app.Name, cmp.Or(scoped[key+"_NAME"], scoped[key+"_DEFAULT_QUEUE"], name))
			}
			items = append(items, item)
		}
	}
	slices.SortStableFunc(items, func(a, b inventoryItem) int { return cmp.Compare(a.Kind, b.Kind) })
	return items
}

// inventoryDriver distinguishes a named override from an inherited driver or a local fallback.
func inventoryDriver(def project.ResourceDefinition, components project.Components, key string, scoped, sources map[string]string) (string, string) {
	root := def.EnvironmentPrefix
	source := key + "_DRIVER"
	if scoped[source] == "" && def.NamedDriversInheritRoot {
		source = root + "_DRIVER"
	}
	driver := def.DefaultDriver
	if def.Key == project.ResourceDatabase && components.DatabaseDriver() != "" {
		driver = components.DatabaseDriver()
	}
	origin := "built-in default"
	if raw := scoped[source]; raw != "" {
		origin = sources[source]
		driver = "unknown"
		if known, ok := def.Driver(raw); ok {
			driver = known.Name
		}
	}
	return driver, origin
}

// inventoryQueueName mirrors QueuePhysicalName in the generated runtime for Apps sharing a transport.
func inventoryQueueName(app, name string) string {
	if !inventoryBackend.MatchString(name) {
		return "[redacted]"
	}
	if app != project.DefaultAppName && !strings.HasPrefix(name, app+"_") {
		return app + "_" + name
	}
	return name
}

// inventoryAccessor confirms the method exists in generated source before suggesting a call.
func inventoryAccessor(item inventoryItem) string {
	def, _ := project.ResourceDefinitionByKey(item.Kind)
	dir := project.ResourcePackagePath(def.PackageName)
	filename := "accessors_gen.go"
	method := str.Of(item.Name).Pascal().String()
	if item.Kind == project.ResourceDatabase {
		filename = "connections_gen.go"
		method = "Get" + method
		if item.Name == "default" {
			if !item.Default {
				return ""
			}
			filename = "connections.go"
			method = "Default"
		}
	}
	file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, filename), nil, parser.SkipObjectResolution)
	if err != nil {
		return ""
	}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != method || fn.Recv == nil || len(fn.Type.Params.List) != 0 || fn.Type.Results.NumFields() == 0 {
			continue
		}
		// Names, Instances and Driver also take no arguments but return metadata.
		switch result := fn.Type.Results.List[0].Type.(type) {
		case *ast.StarExpr, *ast.SelectorExpr:
		case *ast.Ident:
			if item.Kind != project.ResourceEvents || result.Name != "Bus" {
				continue
			}
		default:
			continue
		}
		return fmt.Sprintf("%s.%s()", file.Name.Name, method)
	}
	return ""
}
