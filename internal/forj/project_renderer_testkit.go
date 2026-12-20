package forj

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"goforj.dev/internal/projectlayout"
	"goforj.dev/project"
)

const legacyTestHTTPDir = "internal/testhttp"

// supportsAppTestkit follows HTTP composition rather than maintaining a second list of components.
func supportsAppTestkit(config *project.Config, app project.App) bool {
	return config.Render.Example == "" && appRenderComponents(config, app).WebAPI
}

// AppTestkit keeps the HTTP providers and the test injector on the same component contract.
func (c templateRenderConfig) AppTestkit() bool {
	return supportsAppTestkit(c.Config, c.App)
}

// legacyTestHTTPClient retains owner APIs even when their implementation moves out of the original generated filename.
func (w projectRenderWorkspace) legacyTestHTTPClient() (bool, error) {
	declarations, err := w.localPackageDeclarations(legacyTestHTTPDir)
	if err != nil {
		return false, err
	}
	return declarations["Client"] && declarations["New"], nil
}

// appTestkitMappings keeps test imports stable as an App's production layout evolves.
func appTestkitMappings(app project.App) []templateMapping {
	dir := filepath.Join("internal", "testing", app.Name)
	return []templateMapping{
		mapTemplateTo("wire/test_http_wire.go.tmpl", filepath.Join(projectlayout.WireDir(".", app), "test_http_wire.go")),
		mapTemplateTo("testing/app.go.tmpl", filepath.Join(dir, "app_generated.go")),
		mapTemplateTo("testing/health_generated_test.go.tmpl", filepath.Join(dir, "health_generated_test.go")),
	}
}

// databaseTestkitMapping keeps service tests independent of the HTTP and Wire packages.
func databaseTestkitMapping(app project.App) templateMapping {
	return mapTemplateTo("testing/testdb.go.tmpl", filepath.Join("internal", "testing", app.Name, "testdb", "database_generated.go"))
}

// supportsDatabaseTestkit includes database-backed CLI and worker Apps without HTTP.
func supportsDatabaseTestkit(config *project.Config, app project.App) bool {
	return config.Render.Example == "" && appRenderComponents(config, app).HasDatabase()
}

// requiresAppProviderRefresh detects shared test providers that an incremental
// App render would leave behind after a framework upgrade.
func (p *ProjectRenderer) requiresAppProviderRefresh(app project.App) (bool, error) {
	components := appRenderComponents(p.config, app)
	httpTestkit := supportsAppTestkit(p.config, app)
	for _, resource := range bindingsFor(components) {
		provider := "NewIsolatedManager"
		switch {
		case resource.Field == "DB" && supportsDatabaseTestkit(p.config, app):
			provider = "NewIsolatedSQLiteConnections"
		case !httpTestkit:
			continue
		case resource.Field == "Features":
			provider = "NewTestManager"
		case resource.Field == "Queues":
			provider = "NewRecordingManager"
		}
		hasProvider, err := p.workspace.localPackageDeclares(project.ResourcePackagePath(resource.Package), provider)
		if err != nil {
			return false, fmt.Errorf("inspect %s test providers: %w", resource.Package, err)
		}
		if !hasProvider {
			return true, nil
		}
	}
	if httpTestkit && components.Auth && components.HasDatabase() {
		local, err := p.workspace.exists("internal/auth/service.go")
		if err != nil || !local {
			return false, err
		}
		isolated, err := p.workspace.localPackageDeclares("internal/auth", "NewIsolatedService")
		if err != nil {
			return false, fmt.Errorf("inspect auth test providers: %w", err)
		}
		if !isolated {
			return true, nil
		}
	}
	return false, nil
}

// validateAppTestkitDestinations checks owner files before either render path writes its first artifact.
func (p *ProjectRenderer) validateAppTestkitDestinations(apps []project.App) error {
	retiring := make(map[string]string)
	inspectedClient := false
	for _, app := range apps {
		app = projectlayout.NormalizeApp(app)
		if supportsDatabaseTestkit(p.config, app) {
			if err := p.validateAppTestkitDestination(databaseTestkitMapping(app).dest); err != nil {
				return err
			}
		} else {
			retiring[app.Name+"/testdb"] = "database disabled"
		}
		if !supportsAppTestkit(p.config, app) {
			reason := "web_api disabled"
			if p.config.Render.Example != "" {
				reason = "example " + p.config.Render.Example
			}
			retiring[app.Name] = reason
			continue
		}
		if !inspectedClient {
			if _, err := p.workspace.legacyTestHTTPClient(); err != nil {
				return fmt.Errorf("generate App tests: inspect local HTTP client: %w", err)
			}
			inspectedClient = true
		}
		for _, mapping := range appTestkitMappings(app) {
			if err := p.validateAppTestkitDestination(mapping.dest); err != nil {
				return err
			}
		}
	}
	return p.validateTestkitRetirement(retiring)
}

// validateTestkitRetirement checks only existing generated helpers, before the renderer publishes changes.
func (p *ProjectRenderer) validateTestkitRetirement(retiring map[string]string, removedTrees ...string) error {
	helpers := make(map[string]*ast.File)
	for app := range retiring {
		dir := "internal/testing/" + app
		file := "app_generated.go"
		if strings.HasSuffix(app, "/testdb") {
			file = "database_generated.go"
		}
		source, err := p.workspace.readFile(dir, file)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if isGeneratedAppTestkitSource(source) {
			// The installed helper reflects the previous component selection and CLI version.
			helper, err := parser.ParseFile(token.NewFileSet(), dir+"/"+file, source, 0)
			if err != nil {
				return fmt.Errorf("check generated App test helper: %w", err)
			}
			helpers[dir] = helper
		}
	}
	if len(helpers) == 0 {
		return nil
	}

	// Read imports directly so build tags and a temporarily incomplete module do not hide tests.
	prefix := strings.TrimSuffix(p.config.GoModuleName, "/") + "/"
	err := fs.WalkDir(os.DirFS(p.workspace.path()), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && slices.Contains(removedTrees, filepath.FromSlash(path)) {
			return fs.SkipDir
		}
		name := entry.Name()
		if path != "." && (strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "vendor" || name == "node_modules" || name == "testdata") {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() || !strings.HasSuffix(name, ".go") {
			return nil
		}
		dir := filepath.ToSlash(filepath.Dir(path))
		local := helpers[dir]
		source, err := p.workspace.readFile(path)
		if err != nil {
			return err
		}
		generatedHTTP := (local != nil || helpers[dir+"/testdb"] != nil) && name == "app_generated.go"
		generatedHelper := local != nil && (name == "health_generated_test.go" || name == "database_generated.go")
		if (generatedHTTP || generatedHelper) && isGeneratedAppTestkitSource(source) {
			return nil
		}
		mode := parser.ImportsOnly
		if local != nil {
			mode = 0
		}
		positions := token.NewFileSet()
		file, err := parser.ParseFile(positions, path, source, mode)
		if err != nil {
			return fmt.Errorf("check App test dependencies: %w", err)
		}
		block := func(dir, symbol string, pos token.Pos) error {
			app := strings.TrimPrefix(dir, "internal/testing/")
			return fmt.Errorf("App %q (%s) would lose %s%s used by %s:%d. Restore the previous App configuration or migrate that test dependency before rendering",
				strings.TrimSuffix(app, "/testdb"), retiring[app], dir, symbol, path, positions.PositionFor(pos, false).Line)
		}
		for _, spec := range file.Imports {
			target, _ := strconv.Unquote(spec.Path.Value)
			if rel, ok := strings.CutPrefix(target, prefix); ok && helpers[rel] != nil {
				return block(rel, "", spec.Path.Pos())
			}
		}
		if local != nil && file.Name.Name == local.Name.Name {
			for _, id := range file.Unresolved {
				if local.Scope.Lookup(id.Name) != nil {
					return block(dir, "."+id.Name, id.Pos())
				}
			}
		}
		return nil
	})
	return p.workspace.logicalError(err)
}

// validateAppTestkitDestination protects sources already owned by the App.
func (p *ProjectRenderer) validateAppTestkitDestination(path string) error {
	content, err := p.workspace.readFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !isGeneratedAppTestkitSource(content) {
		return fmt.Errorf("generate App tests: %s is already owned by the application", path)
	}
	return nil
}

// renderAppTestkit reconciles only the test files belonging to one App.
func (p *ProjectRenderer) renderAppTestkit(app project.App) error {
	database := []templateMapping{databaseTestkitMapping(app)}
	if supportsDatabaseTestkit(p.config, app) {
		if err := p.writeTemplateMappingsForApp(app, database); err != nil {
			return err
		}
	} else if _, err := p.removeGeneratedAppTestkitFiles(database); err != nil {
		return err
	}
	mappings := appTestkitMappings(app)
	if !supportsAppTestkit(p.config, app) {
		_, err := p.removeGeneratedAppTestkitFiles(mappings)
		return err
	}
	return p.writeTemplateMappingsForApp(app, mappings)
}

// isGeneratedAppTestkitSource identifies the generator's header before changing a file.
func isGeneratedAppTestkitSource(content []byte) bool {
	first, rest, _ := bytes.Cut(content, []byte{'\n'})
	if string(bytes.TrimSuffix(first, []byte{'\r'})) == "//go:build wireinject" {
		first, _, _ = bytes.Cut(bytes.TrimLeft(rest, "\r\n"), []byte{'\n'})
	}
	return string(bytes.TrimSuffix(first, []byte{'\r'})) == "// Code generated by GoForj CLI. DO NOT EDIT."
}

// removeAppTestkit removes retired generated sources while preserving tests and fixtures authored by the App owner.
func (p *ProjectRenderer) removeAppTestkit(app project.App) ([]string, error) {
	return p.removeGeneratedAppTestkitFiles(append(appTestkitMappings(app), databaseTestkitMapping(app)))
}

// removeGeneratedAppTestkitFiles removes only sources that still carry the generator header.
func (p *ProjectRenderer) removeGeneratedAppTestkitFiles(mappings []templateMapping) ([]string, error) {
	var removed []string
	for _, mapping := range mappings {
		content, err := p.workspace.readFile(mapping.dest)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return removed, err
		}
		if !isGeneratedAppTestkitSource(content) {
			continue
		}
		changed, err := p.workspace.removeFileIfExists(mapping.dest)
		if err != nil {
			return removed, err
		}
		if changed {
			removed = append(removed, mapping.dest)
		}
	}
	return removed, nil
}
