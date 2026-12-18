package eval

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
)

// newGoDocumentation checks only new production files so pre-existing omissions cannot count against an agent.
func newGoDocumentation(root string, changes []ProjectChange) EndpointResult {
	result := EndpointResult{ID: "new-go-doc-comments", Kind: RequirementQuality, Status: EndpointIneligible, Details: "no new declarations in application code"}
	checked, missing := 0, 0
	var examples []string
	for _, change := range changes {
		name := filepath.ToSlash(change.Path)
		if change.Before.Kind != "" || change.After.Kind != "file" || !filepath.IsLocal(name) || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		positions := token.NewFileSet()
		file, err := parser.ParseFile(positions, filepath.Join(root, name), nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			result.Details = fmt.Sprintf("could not parse %q", name)
			return result
		}
		if ast.IsGenerated(file) {
			continue
		}
		check := func(id *ast.Ident, doc *ast.CommentGroup) {
			if id.Name == "_" {
				return
			}
			checked++
			words := strings.Fields(doc.Text())
			if len(words) > 0 && strings.TrimRight(words[0], ".,:") == id.Name {
				return
			}
			missing++
			if len(examples) < 3 {
				examples = append(examples, fmt.Sprintf("%s:%d %s", name, positions.PositionFor(id.Pos(), false).Line, id.Name))
			}
		}
		for _, decl := range file.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				check(d.Name, d.Doc)
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					doc := d.Doc
					if len(d.Specs) > 1 {
						doc = nil
					}
					switch s := spec.(type) {
					case *ast.TypeSpec:
						if s.Doc != nil {
							doc = s.Doc
						}
						check(s.Name, doc)
					case *ast.ValueSpec:
						if s.Doc != nil {
							doc = s.Doc
						}
						for _, id := range s.Names {
							check(id, doc)
						}
					}
				}
			}
		}
	}
	if checked > 0 {
		result.Status = EndpointPassed
		result.Details = fmt.Sprintf("%d declarations checked", checked)
	}
	if missing > 0 {
		result.Status = EndpointFailed
		result.Details = fmt.Sprintf("%d of %d declarations lack a doc comment starting with their name (%s)", missing, checked, strings.Join(examples, ", "))
	}
	return result
}

// invoiceValidationCalls distinguishes framework validation from manual checks that produce the same HTTP response.
func invoiceValidationCalls(root string) EndpointResult {
	result := EndpointResult{ID: "invoice-validation-api", Kind: RequirementQuality, Status: EndpointFailed, Details: "expected web.BindValid with input.Define rules in Controller.Store"}
	file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(root, "internal/invoices/controller.go"), nil, 0)
	if err != nil {
		result.Status = EndpointIneligible
		result.Details = "could not parse controller"
		return result
	}
	imports := wireImportPaths(file)
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "Store" || functionReceiverName(fn) != "Controller" || fn.Body == nil {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) < 2 || !importedConventionCall(call, imports, "goforj.dev/web", "BindValid") {
				return true
			}
			rules := call.Args[1]
			if id, ok := rules.(*ast.Ident); ok && id.Obj != nil {
				switch d := id.Obj.Decl.(type) {
				case *ast.ValueSpec:
					if len(d.Values) == 1 {
						rules = d.Values[0]
					}
				case *ast.AssignStmt:
					if len(d.Rhs) == 1 {
						rules = d.Rhs[0]
					}
				}
			}
			if define, ok := rules.(*ast.CallExpr); ok && importedConventionCall(define, imports, "goforj.dev/validation/input", "Define") {
				result.Status = EndpointPassed
				result.Details = "Controller.Store uses web.BindValid with input.Define"
			}
			return true
		})
	}
	return result
}

// importedConventionCall resolves explicit type arguments and import aliases without accepting unrelated methods.
func importedConventionCall(call *ast.CallExpr, imports map[string]string, path, method string) bool {
	expr := call.Fun
	switch f := expr.(type) {
	case *ast.IndexExpr:
		expr = f.X
	case *ast.IndexListExpr:
		expr = f.X
	}
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != method {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Obj == nil && imports[id.Name] == path
}
