package forj

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"path"
	"strconv"
	"strings"

	"golang.org/x/tools/go/ast/astutil"
)

// resourceImportMove maps one legacy import and any declarations that move to a separate package.
type resourceImportMove struct {
	resource         string
	splitNames       map[string]string
	keepLegacyImport bool
}

// legacyResourcePackagePath identifies a flat-layout import for the one-time migration.
func legacyResourcePackagePath(family string) string {
	return "internal/" + family
}

// rewriteResourceImports preserves owner declarations and distinguishes selectors in the old mixed packages.
func rewriteResourceImports(name string, source []byte, moves map[string]resourceImportMove, samePackageNames map[string]string) ([]byte, error) {
	if !bytes.Contains(source, []byte("/internal/")) && len(samePackageNames) == 0 {
		return source, nil
	}
	set := token.NewFileSet()
	file, err := parser.ParseFile(set, name, source, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	changed := false
	for _, spec := range append([]*ast.ImportSpec(nil), file.Imports...) {
		old, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return nil, err
		}
		move, ok := moves[old]
		if !ok {
			continue
		}
		if len(move.splitNames) == 0 {
			if move.resource == old {
				continue
			}
			spec.Path.Value = strconv.Quote(move.resource)
			changed = true
			continue
		}

		reference := resourceImportQualifier(spec, old)
		if reference == "." || reference == "_" {
			return nil, fmt.Errorf("%s imports the mixed package %s as %q; use a named import before migrating", name, old, reference)
		}
		type relocatedSelector struct {
			selector    *ast.SelectorExpr
			destination string
		}
		var split []relocatedSelector
		usedOriginal := false
		ast.Inspect(file, func(node ast.Node) bool {
			selector, ok := node.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			qualifier, ok := selector.X.(*ast.Ident)
			if !ok || qualifier.Obj != nil || qualifier.Name != reference {
				return true
			}
			if destination := move.splitNames[selector.Sel.Name]; destination != "" {
				split = append(split, relocatedSelector{selector, destination})
			} else {
				usedOriginal = true
			}
			return true
		})
		if len(split) > 0 {
			if !usedOriginal {
				explicit := ""
				if spec.Name != nil {
					explicit = spec.Name.Name
				}
				astutil.DeleteNamedImport(set, file, explicit, old)
				if move.keepLegacyImport {
					// Imports of the retained package can initialize its dependencies.
					astutil.AddNamedImport(set, file, "_", old)
				}
			}
			for _, item := range split {
				alias, err := resourceImportAlias(file, item.destination)
				if err != nil {
					return nil, err
				}
				addResourceImport(set, file, alias, item.destination)
				item.selector.X = ast.NewIdent(alias)
			}
			changed = true
		}
		if usedOriginal && move.resource != old {
			spec.Path.Value = strconv.Quote(move.resource)
			changed = true
		}
	}
	if len(samePackageNames) > 0 && !strings.HasSuffix(file.Name.Name, "_test") {
		imports := make(map[string]bool, len(file.Imports))
		for _, spec := range file.Imports {
			if spec.Name != nil {
				imports[spec.Name.Name] = true
			} else if imported, err := strconv.Unquote(spec.Path.Value); err == nil {
				imports[path.Base(imported)] = true
			}
		}
		aliases := make(map[string]string)
		var targets []string
		literalTypes := make(map[*ast.KeyValueExpr]ast.Expr)
		var rewriteErr error
		astutil.Apply(file, func(cursor *astutil.Cursor) bool {
			if rewriteErr != nil {
				return false
			}
			if literal, ok := cursor.Node().(*ast.CompositeLit); ok {
				for _, element := range literal.Elts {
					if pair, ok := element.(*ast.KeyValueExpr); ok {
						literalTypes[pair] = resourceLiteralType(literal.Type)
					}
				}
			}
			identifier, ok := cursor.Node().(*ast.Ident)
			if !ok || identifier.Obj != nil || samePackageNames[identifier.Name] == "" {
				return true
			}
			switch parent := cursor.Parent().(type) {
			case *ast.SelectorExpr:
				// A moved type can be the receiver in a method expression.
				if cursor.Name() != "X" || imports[identifier.Name] {
					return true
				}
			case *ast.ImportSpec, *ast.Field, *ast.LabeledStmt, *ast.BranchStmt:
				if cursor.Name() != "Type" {
					return true
				}
			case *ast.File:
				return true
			case *ast.KeyValueExpr:
				if cursor.Name() == "Key" {
					switch literalTypes[parent].(type) {
					case *ast.MapType, *ast.ArrayType:
						// A map key or array index can refer to a moved declaration.
					case *ast.StructType:
						return true
					default:
						rewriteErr = fmt.Errorf("%s: cannot classify literal key %s before moving the resource; use an explicit literal type", set.Position(identifier.Pos()), identifier.Name)
						return false
					}
				}
			}
			target := samePackageNames[identifier.Name]
			if !ast.IsExported(identifier.Name) {
				rewriteErr = fmt.Errorf("%s: %s moves to %s and is unexported; reconcile this reference before migrating", set.Position(identifier.Pos()), identifier.Name, target)
				return false
			}
			alias := aliases[target]
			if alias == "" {
				alias, rewriteErr = resourceImportAlias(file, target)
				if rewriteErr != nil {
					return false
				}
				aliases[target] = alias
				targets = append(targets, target)
			}
			cursor.Replace(&ast.SelectorExpr{X: ast.NewIdent(alias), Sel: ast.NewIdent(identifier.Name)})
			changed = true
			return false
		}, nil)
		if rewriteErr != nil {
			return nil, rewriteErr
		}
		for _, target := range targets {
			addResourceImport(set, file, aliases[target], target)
		}
	}
	if !changed {
		return source, nil
	}
	var formatted bytes.Buffer
	if err := format.Node(&formatted, set, file); err != nil {
		return nil, err
	}
	return formatted.Bytes(), nil
}

// resourceLiteralType resolves composite literal types declared in the same file.
func resourceLiteralType(expression ast.Expr) ast.Expr {
	identifier, ok := expression.(*ast.Ident)
	if ok && identifier.Obj != nil {
		if declaration, ok := identifier.Obj.Decl.(*ast.TypeSpec); ok {
			return declaration.Type
		}
	}
	return expression
}

// resourceImportAlias uses a fresh qualifier when an existing import could be shadowed.
func resourceImportAlias(file *ast.File, target string) (string, error) {
	used := map[string]bool{}
	mayShadow := map[string]bool{}
	astutil.Apply(file, func(cursor *astutil.Cursor) bool {
		identifier, ok := cursor.Node().(*ast.Ident)
		if !ok {
			return true
		}
		used[identifier.Name] = true
		switch cursor.Parent().(type) {
		case *ast.ImportSpec:
			return true
		case *ast.SelectorExpr:
			if cursor.Name() == "X" && identifier.Obj == nil {
				return true
			}
		}
		mayShadow[identifier.Name] = true
		return true
	}, nil)
	for _, spec := range file.Imports {
		current, _ := strconv.Unquote(spec.Path.Value)
		alias := resourceImportQualifier(spec, current)
		used[alias] = true
		if current != target {
			continue
		}
		if alias == "." || alias == "_" {
			return "", fmt.Errorf("cannot reference %s through its %q import", target, alias)
		}
		if !mayShadow[alias] {
			return alias, nil
		}
	}
	preferred := path.Base(target)
	if !used[preferred] {
		return preferred, nil
	}
	for suffix := 2; ; suffix++ {
		alias := preferred + strconv.Itoa(suffix)
		if !used[alias] {
			return alias, nil
		}
	}
}

// resourceImportQualifier returns the name used to access a resource import.
func resourceImportQualifier(spec *ast.ImportSpec, target string) string {
	if spec.Name != nil {
		return spec.Name.Name
	}
	return path.Base(target)
}

// collectResourceDeclarations reads package-level names without resolving driver dependencies.
func collectResourceDeclarations(name string, source []byte, destination string, names map[string]string) error {
	file, err := parser.ParseFile(token.NewFileSet(), name, source, 0)
	if err != nil {
		return err
	}
	for declaration := range file.Scope.Objects {
		names[declaration] = destination
	}
	return nil
}

// addResourceImport preserves existing selectors by allowing a distinct, unshadowed alias for the same package.
func addResourceImport(set *token.FileSet, file *ast.File, alias, target string) {
	for _, spec := range file.Imports {
		current, _ := strconv.Unquote(spec.Path.Value)
		if current == target && resourceImportQualifier(spec, current) == alias {
			return
		}
	}
	if alias == path.Base(target) {
		astutil.AddImport(set, file, target)
		return
	}
	astutil.AddNamedImport(set, file, alias, target)
}
