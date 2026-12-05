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

	"github.com/goforj/goforj/project"
	"golang.org/x/tools/go/ast/astutil"
)

// resourceImportMove maps one legacy import and any declarations that move to a separate package.
type resourceImportMove struct {
	resource   string
	split      string
	splitNames map[string]bool
}

// legacyResourcePackagePath identifies a flat-layout import for the one-time migration.
func legacyResourcePackagePath(family string) string {
	return "internal/" + family
}

// resourceImportMoves derives package moves from the same family layout used by rendering.
func resourceImportMoves(module string, families []string, events map[string]bool) map[string]resourceImportMove {
	moves := make(map[string]resourceImportMove, len(families))
	for _, family := range families {
		legacy := module + "/" + legacyResourcePackagePath(family)
		target := module + "/" + project.ResourcePackagePath(family)
		moves[legacy] = resourceImportMove{resource: target}
	}
	if legacy := module + "/" + legacyResourcePackagePath("events"); moves[legacy].resource != "" {
		moves[legacy] = resourceImportMove{
			resource: legacy, split: moves[legacy].resource, splitNames: events,
		}
	}
	if legacy := module + "/internal/mail"; moves[legacy].resource != "" {
		moves[legacy] = resourceImportMove{
			resource: module + "/internal/resources/mail", split: module + "/internal/auth",
			splitNames: map[string]bool{"AuthDelivery": true, "NewAuthDelivery": true},
		}
	}
	return moves
}

// rewriteResourceImports preserves owner declarations and distinguishes selectors in the old mixed packages.
func rewriteResourceImports(name string, source []byte, moves map[string]resourceImportMove, fallbackEvents string, samePackageNames map[string]bool) ([]byte, error) {
	if !bytes.Contains(source, []byte("/internal/")) && fallbackEvents == "" {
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
		if move.split == "" {
			spec.Path.Value = strconv.Quote(move.resource)
			changed = true
			continue
		}

		reference := path.Base(old)
		if spec.Name != nil {
			reference = spec.Name.Name
		}
		if reference == "." || reference == "_" {
			return nil, fmt.Errorf("%s imports the mixed package %s as %q; use a named import before migrating", name, old, reference)
		}
		var split []*ast.SelectorExpr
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
			if move.splitNames[selector.Sel.Name] {
				split = append(split, selector)
			} else {
				usedOriginal = true
			}
			return true
		})
		if len(split) > 0 {
			alias, err := resourceImportAlias(file, move.split)
			if err != nil {
				return nil, err
			}
			addResourceImport(set, file, alias, move.split)
			for _, selector := range split {
				selector.X = ast.NewIdent(alias)
			}
			if !usedOriginal {
				explicit := ""
				if spec.Name != nil {
					explicit = spec.Name.Name
				}
				astutil.DeleteNamedImport(set, file, explicit, old)
			}
			changed = true
		}
		if usedOriginal && move.resource != old {
			spec.Path.Value = strconv.Quote(move.resource)
			changed = true
		}
	}
	if fallbackEvents != "" && len(samePackageNames) > 0 {
		alias, err := resourceImportAlias(file, fallbackEvents)
		if err != nil {
			return nil, err
		}
		imports := make(map[string]bool, len(file.Imports))
		for _, spec := range file.Imports {
			if spec.Name != nil {
				imports[spec.Name.Name] = true
			} else if imported, err := strconv.Unquote(spec.Path.Value); err == nil {
				imports[path.Base(imported)] = true
			}
		}
		unqualified := false
		astutil.Apply(file, func(cursor *astutil.Cursor) bool {
			identifier, ok := cursor.Node().(*ast.Ident)
			if !ok || identifier.Obj != nil || !samePackageNames[identifier.Name] {
				return true
			}
			switch cursor.Parent().(type) {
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
					return true
				}
			}
			cursor.Replace(&ast.SelectorExpr{X: ast.NewIdent(alias), Sel: ast.NewIdent(identifier.Name)})
			unqualified = true
			return false
		}, nil)
		if unqualified {
			addResourceImport(set, file, alias, fallbackEvents)
			changed = true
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

// resourceImportAlias reuses an existing import and avoids colliding with owner identifiers.
func resourceImportAlias(file *ast.File, target string) (string, error) {
	for _, spec := range file.Imports {
		current, _ := strconv.Unquote(spec.Path.Value)
		if current != target {
			continue
		}
		if spec.Name == nil {
			return path.Base(target), nil
		}
		if spec.Name.Name == "." || spec.Name.Name == "_" {
			return "", fmt.Errorf("cannot reference %s through its %q import", target, spec.Name.Name)
		}
		return spec.Name.Name, nil
	}
	used := map[string]bool{}
	ast.Inspect(file, func(node ast.Node) bool {
		if identifier, ok := node.(*ast.Ident); ok {
			used[identifier.Name] = true
		}
		return true
	})
	for _, spec := range file.Imports {
		if spec.Name == nil {
			current, _ := strconv.Unquote(spec.Path.Value)
			used[path.Base(current)] = true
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

// collectResourceDeclarations reads package-level names without resolving driver dependencies.
func collectResourceDeclarations(name string, source []byte, names map[string]bool) error {
	file, err := parser.ParseFile(token.NewFileSet(), name, source, 0)
	if err != nil {
		return err
	}
	for name := range file.Scope.Objects {
		names[name] = true
	}
	return nil
}

// addResourceImport keeps an existing import spelling when a mixed package already imports the destination.
func addResourceImport(set *token.FileSet, file *ast.File, alias, target string) {
	for _, spec := range file.Imports {
		current, _ := strconv.Unquote(spec.Path.Value)
		if current == target {
			return
		}
	}
	if alias == path.Base(target) {
		astutil.AddImport(set, file, target)
		return
	}
	astutil.AddNamedImport(set, file, alias, target)
}
