package forj

import (
	"go/ast"
	"go/token"
	"path/filepath"

	"github.com/goforj/goforj/project"
)

// ownerGoSource pairs a parsed owner file with its project-relative path.
type ownerGoSource struct {
	path string
	file *ast.File
}

// ingressResourceType identifies a package-level type and the imports in its declaring file.
type ingressResourceType struct {
	object  *ast.Object
	imports map[string]string
}

// ingressResourceScope resolves carrier types using file-local imports and package-level declarations.
type ingressResourceScope struct {
	imports map[string]string
	types   map[string][]ingressResourceType
}

// ingressResourceDependency returns the first owner file that uses an ingress accessor for the resource.
func ingressResourceDependency(files []ownerGoSource, modulePath string, resource project.ResourceKey) string {
	if modulePath == "" || len(files) == 0 {
		return ""
	}
	scopes := make([]ingressResourceScope, len(files))
	packages := make(map[string]map[string][]ingressResourceType)
	for i, source := range files {
		name := source.file.Name.Name
		types := packages[name]
		if types == nil {
			types = make(map[string][]ingressResourceType)
			packages[name] = types
		}
		imports := ingressCarrierImports(source.file, modulePath)
		scopes[i] = ingressResourceScope{imports: imports, types: types}
		for name, object := range source.file.Scope.Objects {
			if _, ok := object.Decl.(*ast.TypeSpec); ok {
				types[name] = append(types[name], ingressResourceType{object: object, imports: imports})
			}
		}
	}
	for i, source := range files {
		if scopes[i].usesResource(source.file, resource) {
			return source.path
		}
	}
	return ""
}

// ingressCarrierImports identifies carrier names under the aliases chosen by one source file.
func ingressCarrierImports(file *ast.File, modulePath string) map[string]string {
	imports := make(map[string]string)
	for _, imported := range file.Imports {
		path, ok := cacheImportPath(imported.Path.Value)
		if !ok {
			continue
		}
		var typeName string
		switch path {
		case modulePath + "/internal/http":
			typeName = "Request"
		case modulePath + "/internal/jobs", modulePath + "/internal/cmd":
			typeName = "Context"
		default:
			continue
		}
		qualifier := filepath.Base(path)
		if imported.Name != nil {
			qualifier = imported.Name.Name
		}
		imports[qualifier] = typeName
	}
	return imports
}

// usesResource recognizes accessors for the resource tracked by preflight.
func (s ingressResourceScope) usesResource(file *ast.File, resource project.ResourceKey) bool {
	found := false
	ast.Inspect(file, func(node ast.Node) bool {
		if found {
			return false
		}
		selector, ok := node.(*ast.SelectorExpr)
		if ok && appResourceGetterMatches(resource, selector.Sel.Name) {
			found = s.receiver(selector.X, make(map[*ast.Object]bool))
		}
		return !found
	})
	return found
}

// receiver follows explicit receiver types, including wrappers that embed a carrier.
func (s ingressResourceScope) receiver(expr ast.Expr, seen map[*ast.Object]bool) bool {
	switch node := ast.Unparen(expr).(type) {
	case *ast.StarExpr:
		return s.receiver(node.X, seen)
	case *ast.UnaryExpr:
		return node.Op == token.AND && s.receiver(node.X, seen)
	case *ast.CompositeLit:
		return s.receiver(node.Type, seen)
	case *ast.TypeAssertExpr:
		return s.receiver(node.Type, seen)
	case *ast.SelectorExpr:
		pkg, ok := node.X.(*ast.Ident)
		return ok && pkg.Obj == nil && s.imports[pkg.Name] == node.Sel.Name
	case *ast.StructType:
		for _, field := range node.Fields.List {
			if len(field.Names) == 0 && s.receiver(field.Type, seen) {
				return true
			}
		}
	case *ast.Ident:
		if node.Obj != nil {
			return s.receiverObject(node.Obj, seen)
		}
		for _, candidate := range s.types[node.Name] {
			scope := ingressResourceScope{imports: candidate.imports, types: s.types}
			if scope.receiverObject(candidate.object, seen) {
				return true
			}
		}
	}
	return false
}

// receiverObject follows a declaration while stopping recursive embedding.
func (s ingressResourceScope) receiverObject(object *ast.Object, seen map[*ast.Object]bool) bool {
	if seen[object] {
		return false
	}
	seen[object] = true
	defer delete(seen, object)

	switch decl := object.Decl.(type) {
	case *ast.Field:
		return s.receiver(decl.Type, seen)
	case *ast.TypeSpec:
		return s.receiver(decl.Type, seen)
	case *ast.ValueSpec:
		if decl.Type != nil {
			return s.receiver(decl.Type, seen)
		}
		for i, name := range decl.Names {
			if name.Obj == object && len(decl.Names) == len(decl.Values) {
				return s.receiver(decl.Values[i], seen)
			}
		}
	case *ast.AssignStmt:
		if len(decl.Lhs) == len(decl.Rhs) {
			for i, lhs := range decl.Lhs {
				if name, ok := lhs.(*ast.Ident); ok && name.Obj == object {
					return s.receiver(decl.Rhs[i], seen)
				}
			}
		}
	}
	return false
}
