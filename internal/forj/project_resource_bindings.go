package forj

import (
	"slices"
	"strings"

	"goforj.dev/project"
)

// resourceBinding pairs each ingress field with its in-process constructor and optional recorder.
type resourceBinding struct {
	Field          string
	Package        string
	Arguments      string
	RecorderImport string
	RecorderType   string
	Fallible       bool
	Close          bool
	Ready          bool
}

// resourceBindings shares field names across production injectors, ingress types and test Apps.
var resourceBindings = map[project.ResourceKey]resourceBinding{
	project.ResourceDatabase:     {Field: "DB", Ready: true},
	project.ResourceCache:        {Field: "Caches", Ready: true},
	project.ResourceFeature:      {Field: "Features", Arguments: "t.Context(), prefix", Fallible: true, Close: true, Ready: true},
	project.ResourceStorage:      {Field: "Storage", Arguments: "t.Context(), t.TempDir()", Fallible: true, Close: true, Ready: true},
	project.ResourceSearch:       {Field: "Searches", Fallible: true, Close: true},
	project.ResourceEvents:       {Field: "Events", RecorderImport: "goforj.dev/events", RecorderType: "events.Fake", Ready: true},
	project.ResourceQueue:        {Field: "Queues", RecorderImport: "goforj.dev/queue", RecorderType: "queue.StatsCollector", Fallible: true, Ready: true},
	project.ResourceMail:         {Field: "Mail", RecorderImport: "goforj.dev/mail/mailfake", RecorderType: "mailfake.Driver"},
	project.ResourceNotification: {Field: "Notifications", Arguments: "prefix", RecorderImport: "goforj.dev/notification/notificationfake", RecorderType: "notificationfake.Fake", Fallible: true, Close: true},
}

// ProjectResources supplies the union of typed fields for shared HTTP, job and command packages.
func (c templateRenderConfig) ProjectResources() []resourceBinding {
	return bindingsFor(c.ProjectComponents)
}

// AppResources supplies only the managers selected by this App in both production and tests.
func (c templateRenderConfig) AppResources() []resourceBinding {
	return bindingsFor(c.Components)
}

// bindingsFor keeps generated struct field order stable independently of catalog ordering.
func bindingsFor(components project.Components) []resourceBinding {
	var resources []resourceBinding
	for _, def := range project.ResourceCatalog() {
		if !def.AppliesTo(components) {
			continue
		}
		resource := resourceBindings[def.Key]
		resource.Package = project.ResourcePackageName(def.PackageName)
		resources = append(resources, resource)
	}
	slices.SortFunc(resources, func(a, b resourceBinding) int { return strings.Compare(a.Field, b.Field) })
	return resources
}

// ManagerType accounts for the database registry's existing Connections type.
func (r resourceBinding) ManagerType() string {
	if r.Field == "DB" {
		return "database.Connections"
	}
	return r.Package + ".Manager"
}

// TestArguments connects the App's own search definitions and recorders to their isolated providers.
func (r resourceBinding) TestArguments(appPackage string) string {
	args := r.Arguments
	if r.Field == "Searches" {
		return "t.Context(), " + appPackage + ".SearchDefinitions()"
	}
	if r.RecorderType != "" {
		if args != "" {
			args += ", "
		}
		args += "a." + r.Field
	}
	return args
}
