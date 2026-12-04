package forj

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"strings"

	"github.com/goforj/goforj/project"
)

// ownerGoSource pairs a parsed owner file with its project-relative path.
type ownerGoSource struct {
	path string
	file *ast.File
}

// ingressResourceCheck resolves selected methods using project-local source.
type ingressResourceCheck struct {
	search  *cacheOwnerDependencySearch
	fset    *token.FileSet
	imports map[string]*types.Package
}

// newIngressResourceCheck prepares a source-only check without running Go commands.
func newIngressResourceCheck(search *cacheOwnerDependencySearch) *ingressResourceCheck {
	return &ingressResourceCheck{
		search: search, fset: token.NewFileSet(), imports: make(map[string]*types.Package),
	}
}

// dependency finds owner calls to generated accessors while preserving the caller's ownership exclusions.
func (c *ingressResourceCheck) dependency(files []ownerGoSource, resource project.ResourceKey) string {
	if c.search.modulePath == "" {
		return ""
	}
	checked := make(map[string]string)
	for _, source := range files {
		if !hasResourceSelector(source.file, resource) {
			continue
		}
		name := source.file.Name.Name
		directory := filepath.Dir(source.path)
		importPath := c.search.modulePath
		if directory != "." {
			importPath += "/" + filepath.ToSlash(directory)
		}
		key := importPath + ":" + name
		dependency, ok := checked[key]
		if !ok {
			dependency = c.checkPackage(importPath, directory, name, files, resource)
			checked[key] = dependency
		}
		if dependency != "" {
			return dependency
		}
	}
	return ""
}

// hasResourceSelector limits type checking to packages that might access the resource.
func hasResourceSelector(file *ast.File, resource project.ResourceKey) bool {
	for node := range ast.Preorder(file) {
		if selector, ok := node.(*ast.SelectorExpr); ok && appResourceGetterMatches(resource, selector.Sel.Name) {
			return true
		}
	}
	return false
}

// checkPackage reports the first owner file whose selected method comes from the generated carrier.
func (c *ingressResourceCheck) checkPackage(importPath, directory, name string, owners []ownerGoSource, resource project.ResourceKey) string {
	files := c.readPackage(directory, name, true)
	info := &types.Info{Selections: make(map[*ast.SelectorExpr]*types.Selection)}
	c.check(importPath, files, info)

	matches := make(map[string]bool)
	for expr, selection := range info.Selections {
		if appResourceGetterMatches(resource, expr.Sel.Name) && c.isCarrierMethod(selection.Obj()) {
			matches[c.fset.PositionFor(expr.Pos(), false).Filename] = true
		}
	}
	for _, owner := range owners {
		if matches[owner.path] {
			return owner.path
		}
	}
	return ""
}

// isCarrierMethod checks the method's declared receiver, including methods promoted from embedded carriers.
func (c *ingressResourceCheck) isCarrierMethod(obj types.Object) bool {
	method, ok := obj.(*types.Func)
	if !ok || method.Pkg() == nil {
		return false
	}
	switch method.Pkg().Path() {
	case c.search.modulePath + "/internal/http":
		return receiverNamed(method, "Request")
	case c.search.modulePath + "/internal/jobs", c.search.modulePath + "/internal/cmd":
		return receiverNamed(method, "Context")
	default:
		return false
	}
}

// receiverNamed matches the defined receiver after removing its pointer or alias.
func receiverNamed(method *types.Func, name string) bool {
	receiver := method.Signature().Recv()
	if receiver == nil {
		return false
	}
	typ := types.Unalias(receiver.Type())
	if pointer, ok := typ.(*types.Pointer); ok {
		typ = types.Unalias(pointer.Elem())
	}
	named, ok := typ.(*types.Named)
	return ok && named.Obj().Name() == name
}

// Import resolves project-local packages so wrappers can embed carriers from another package.
func (c *ingressResourceCheck) Import(path string) (*types.Package, error) {
	if pkg, seen := c.imports[path]; seen {
		if pkg == nil {
			return nil, fmt.Errorf("import cycle through %s", path)
		}
		return pkg, nil
	}
	directory, ok := c.search.localImportDirectory(path)
	if !ok {
		return nil, fmt.Errorf("package %s is outside the project", path)
	}
	files := c.readPackage(directory, "", false)
	if len(files) == 0 {
		return nil, fmt.Errorf("no Go source in %s", path)
	}
	c.imports[path] = nil
	pkg := c.check(path, files, nil)
	c.imports[path] = pkg
	return pkg, nil
}

// check retains method selections even when an unrelated dependency cannot be resolved from source.
func (c *ingressResourceCheck) check(path string, files []*ast.File, info *types.Info) *types.Package {
	config := types.Config{Importer: c, IgnoreFuncBodies: info == nil, Error: func(error) {}}
	pkg, _ := config.Check(path, c.fset, files, info)
	return pkg
}

// readPackage loads declarations and optionally test files from one project directory.
func (c *ingressResourceCheck) readPackage(directory, name string, includeTests bool) []*ast.File {
	entries, _ := os.ReadDir(c.search.workspace.path(directory))
	var files []*ast.File
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || (!includeTests && strings.HasSuffix(entry.Name(), "_test.go")) {
			continue
		}
		logical := filepath.Join(directory, entry.Name())
		source, err := c.search.workspace.readFile(logical)
		if err != nil {
			continue
		}
		file, err := parser.ParseFile(c.fset, logical, source, parser.SkipObjectResolution)
		if err != nil || (name != "" && file.Name.Name != name) {
			continue
		}
		name = file.Name.Name
		files = append(files, file)
	}
	return files
}
