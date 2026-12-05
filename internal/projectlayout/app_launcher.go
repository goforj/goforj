package projectlayout

import (
	"bytes"
	"go/format"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"text/template"

	"github.com/goforj/goforj/project"
	"github.com/goforj/goforj/templates"
)

// AppLauncherTemplate is the template for conventional App entry points.
const AppLauncherTemplate = "cmd/app/main.go.tmpl"

var appLauncherTemplate = template.Must(template.ParseFS(templates.FS, AppLauncherTemplate))

// AppLauncherAt identifies the conventional launcher path of an App.
func AppLauncherAt(name string) (project.App, bool) {
	parts := strings.Split(filepath.ToSlash(name), "/")
	if len(parts) != 3 || parts[0] != "cmd" || parts[2] != "main.go" || !project.IsSafeAppName(parts[1]) || project.IsReservedAppName(parts[1]) {
		return project.App{}, false
	}
	return project.AppForName(parts[1]), true
}

// GeneratedAppLauncher accepts the stock launcher with either Web UI setting.
// Formatting changes are harmless. Additional code, comments, and directives
// require the owner to reconcile the file before rendering.
func GeneratedAppLauncher(source []byte, module string, app project.App) bool {
	if module == "" {
		return false
	}
	formatted, err := format.Source(source)
	if err != nil {
		return false
	}
	for _, webUI := range []bool{false, true} {
		generated, err := RenderAppLauncher(module, app, webUI)
		if err == nil && bytes.Equal(formatted, generated) {
			return true
		}
	}
	return false
}

// RenderAppLauncher returns the formatted launcher for the App's Web UI setting.
func RenderAppLauncher(module string, app project.App, webUI bool) ([]byte, error) {
	data := struct {
		GoModuleName   string
		WireImportPath string
		Components     project.Components
	}{
		GoModuleName:   module,
		WireImportPath: filepath.ToSlash(WireDir(".", app)),
		Components:     project.Components{WebUI: webUI},
	}
	var source bytes.Buffer
	if err := appLauncherTemplate.Execute(&source, data); err != nil {
		return nil, err
	}
	return format.Source(source.Bytes())
}

// AppLauncherModule identifies the module of a rendered launcher from its App's Wire import.
func AppLauncherModule(source []byte, app project.App) string {
	file, err := parser.ParseFile(token.NewFileSet(), "", source, parser.ImportsOnly)
	if err != nil {
		return ""
	}
	wireSuffix := "/" + filepath.ToSlash(WireDir(".", app))
	for _, spec := range file.Imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err == nil {
			if module, found := strings.CutSuffix(importPath, wireSuffix); found {
				return module
			}
		}
	}
	return ""
}
