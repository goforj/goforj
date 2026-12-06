package forj

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/goforj/goforj/project"
)

// ownerGoSource pairs a parsed owner file with its project-relative path.
type ownerGoSource struct {
	path string
	file *ast.File
}

// ingressResourceCheck compares project-local types before and after removing the generated accessors.
type ingressResourceCheck struct {
	search   *cacheOwnerDependencySearch
	resource project.ResourceKey
	builds   []ingressBuildCheck
	planned  bool
	exports  map[string]string
}

// ingressBuildCheck keeps the two type universes for one project build.
type ingressBuildCheck struct {
	before *ingressImporter
	after  *ingressImporter
}

// newIngressResourceCheck prepares a source-only check for a single resource family.
func newIngressResourceCheck(search *cacheOwnerDependencySearch, resource project.ResourceKey) *ingressResourceCheck {
	return &ingressResourceCheck{search: search, resource: resource}
}

// dependency finds owner code that would fail to type-check after the generated accessors disappear.
func (c *ingressResourceCheck) dependency(files []ownerGoSource) string {
	if c.search.modulePath == "" || len(files) == 0 {
		return ""
	}
	if !c.planned {
		c.planBuilds()
	}
	if len(c.builds) == 0 {
		return ""
	}

	directory := filepath.Dir(files[0].path)
	importPath := c.search.modulePath
	if directory != "." {
		importPath += "/" + filepath.ToSlash(directory)
	}
	var packages []string
	for _, source := range files {
		name := source.file.Name.Name
		if !slices.Contains(packages, name) {
			packages = append(packages, name)
		}
	}
	for _, build := range c.builds {
		for _, name := range packages {
			original := build.before.errors(importPath, directory, name)
			removed := build.after.errors(importPath, directory, name)
			for _, owner := range files {
				for _, diagnostic := range removed[owner.path] {
					if !slices.Contains(original[owner.path], diagnostic) {
						return owner.path
					}
				}
			}
		}
	}
	return ""
}

// planBuilds skips projects that have no generated ingress accessors to remove.
func (c *ingressResourceCheck) planBuilds() {
	c.planned = true
	var imports []string
	var hasAccessor bool
	for _, template := range []string{ingressCommandTemplate, ingressHTTPTemplate, ingressJobTemplate} {
		path := strings.TrimSuffix(template, ".tmpl")
		content, err := c.search.workspace.readFile(path)
		if err != nil || !strings.HasPrefix(string(content), ingressGeneratedMarker+"\n") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, content, parser.SkipObjectResolution)
		if err != nil || !slices.ContainsFunc(file.Decls, c.resourceMethod) {
			continue
		}
		hasAccessor = true
		for _, spec := range file.Imports {
			if importPath, ok := cacheImportPath(spec.Path.Value); ok {
				if _, local := c.search.localImportDirectory(importPath); !local {
					imports = append(imports, importPath)
				}
			}
		}
	}
	if !hasAccessor {
		return
	}
	if len(imports) != 0 {
		c.exports = ingressExportFiles(c.search.workspace, imports)
	}
	for _, profile := range ingressBuildProfiles(c.search.workspace) {
		c.builds = append(c.builds, ingressBuildCheck{
			before: c.newImporter(profile, false), after: c.newImporter(profile, true),
		})
	}
}

// resourceMethod identifies the generated accessors that the proposed component set removes.
func (c *ingressResourceCheck) resourceMethod(declaration ast.Decl) bool {
	method, ok := declaration.(*ast.FuncDecl)
	return ok && method.Recv != nil && appResourceGetterMatches(c.resource, method.Name.Name)
}

// removeResource removes the accessor methods and their matching field from the generated API.
func (c *ingressResourceCheck) removeResource(file *ast.File) {
	file.Decls = slices.DeleteFunc(file.Decls, c.resourceMethod)
	for _, decl := range file.Decls {
		group, ok := decl.(*ast.GenDecl)
		if !ok || group.Tok != token.TYPE {
			continue
		}
		for _, spec := range group.Specs {
			typ := spec.(*ast.TypeSpec)
			if typ.Name.Name != "Resources" {
				continue
			}
			if resource, ok := typ.Type.(*ast.StructType); ok {
				resource.Fields.List = slices.DeleteFunc(resource.Fields.List, func(field *ast.Field) bool {
					return len(field.Names) == 1 && appResourceGetterMatches(c.resource, field.Names[0].Name)
				})
			}
		}
	}
}

// ingressImporter resolves one build's project-local packages without calling the Go toolchain.
type ingressImporter struct {
	check    *ingressResourceCheck
	profile  ingressBuildProfile
	remove   bool
	fset     *token.FileSet
	imports  map[string]*types.Package
	external types.Importer
}

// newImporter creates an independent type universe for one side of the comparison.
func (c *ingressResourceCheck) newImporter(profile ingressBuildProfile, remove bool) *ingressImporter {
	fset := token.NewFileSet()
	return &ingressImporter{
		check: c, profile: profile, remove: remove,
		fset: fset, imports: make(map[string]*types.Package),
		external: ingressExportImporter(fset, c.exports),
	}
}

// errors records project-relative diagnostics while allowing unrelated external imports to remain unresolved.
func (c *ingressImporter) errors(importPath, directory, name string) map[string][]string {
	files := c.readPackage(importPath, directory, name, true)
	diagnostics := make(map[string][]string)
	c.typeCheck(importPath, files, func(err error) {
		if err, ok := err.(types.Error); ok {
			position := c.fset.PositionFor(err.Pos, false)
			diagnostics[position.Filename] = append(diagnostics[position.Filename], fmt.Sprintf("%d:%d: %s", position.Line, position.Column, err.Msg))
		}
	})
	return diagnostics
}

// Import resolves project-owned wrappers and carriers in the same build profile as their callers.
func (c *ingressImporter) Import(path string) (*types.Package, error) {
	if pkg, seen := c.imports[path]; seen {
		if pkg == nil {
			return nil, fmt.Errorf("import cycle through %s", path)
		}
		return pkg, nil
	}
	directory, ok := c.check.search.localImportDirectory(path)
	if !ok {
		return c.external.Import(path)
	}
	files := c.readPackage(path, directory, "", false)
	if len(files) == 0 {
		return nil, fmt.Errorf("no Go source in %s", path)
	}
	c.imports[path] = nil
	pkg := c.typeCheck(path, files, nil)
	c.imports[path] = pkg
	return pkg, nil
}

// typeCheck keeps checking project code after unrelated errors.
func (c *ingressImporter) typeCheck(path string, files []*ast.File, report func(error)) *types.Package {
	config := types.Config{Importer: c, IgnoreFuncBodies: report == nil, Error: func(err error) {
		if report != nil {
			report(err)
		}
	}}
	pkg, _ := config.Check(path, c.fset, files, nil)
	return pkg
}

// readPackage uses Go's file selection and removes only the affected generated methods in the proposed API.
func (c *ingressImporter) readPackage(importPath, directory, name string, includeTests bool) []*ast.File {
	physical := c.check.search.workspace.path(directory)
	entries, _ := os.ReadDir(physical)
	var files []*ast.File
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || (!includeTests && strings.HasSuffix(entry.Name(), "_test.go")) {
			continue
		}
		if !c.profile.includes(importPath, physical, entry.Name()) {
			continue
		}
		logical := filepath.Join(directory, entry.Name())
		source, err := c.check.search.workspace.readFile(logical)
		if err != nil {
			continue
		}
		file, err := parser.ParseFile(c.fset, logical, source, parser.SkipObjectResolution)
		if err != nil || (name != "" && file.Name.Name != name) {
			continue
		}
		if c.remove && strings.HasPrefix(string(source), ingressGeneratedMarker+"\n") {
			c.check.removeResource(file)
		}
		name = file.Name.Name
		files = append(files, file)
	}
	return files
}
