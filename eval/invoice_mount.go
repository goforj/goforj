package eval

import (
	"go/ast"
	"go/token"
	"strconv"
)

// hasProtectedInvoiceMount recognizes the generated mount composition for the invoice evaluation.
func hasProtectedInvoiceMount(file *ast.File) bool {
	webPackage := ""
	for _, spec := range file.Imports {
		path, _ := strconv.Unquote(spec.Path.Value)
		if path == "github.com/goforj/web" {
			webPackage = "web"
			if spec.Name != nil {
				webPackage = spec.Name.Name
			}
		}
	}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if ok && fn.Recv == nil && fn.Name.Name == "ProvideRoutes" && fn.Body != nil && webPackage != "" {
			return invoiceMountReturned(fn.Body.List, webPackage)
		}
	}
	return false
}

// invoiceMountReturned requires exactly one protected invoice mount on the returned map.
func invoiceMountReturned(body []ast.Stmt, webPackage string) bool {
	if len(body) < 2 {
		return false
	}
	decl, ok := body[0].(*ast.DeclStmt)
	if !ok {
		return false
	}
	gen, ok := decl.Decl.(*ast.GenDecl)
	if !ok || gen.Tok != token.VAR || len(gen.Specs) != 1 {
		return false
	}
	spec, ok := gen.Specs[0].(*ast.ValueSpec)
	if !ok || len(spec.Names) != 1 || len(spec.Values) != 0 || !invoiceSelector(spec.Type, webPackage, "RouteMap") {
		return false
	}
	root := spec.Names[0].Name
	type scope struct{ api, protected bool }
	scopes := map[string]scope{}
	mounted := false
	for i, statement := range body[1:] {
		switch stmt := statement.(type) {
		case *ast.AssignStmt:
			if stmt.Tok != token.DEFINE || len(stmt.Lhs) != 1 || len(stmt.Rhs) != 1 {
				return false
			}
			id, ok := stmt.Lhs[0].(*ast.Ident)
			call, invoked := stmt.Rhs[0].(*ast.CallExpr)
			if !ok || !invoked {
				return false
			}
			if invoiceSelector(call.Fun, root, "Group") && len(call.Args) == 1 {
				path, ok := call.Args[0].(*ast.BasicLit)
				if !ok {
					return false
				}
				prefix, _ := strconv.Unquote(path.Value)
				scopes[id.Name] = scope{api: prefix == "/api/v1"}
				continue
			}
			method, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || method.Sel.Name != "With" {
				return false
			}
			parent, ok := method.X.(*ast.Ident)
			if !ok {
				return false
			}
			group, known := scopes[parent.Name]
			if !known {
				return false
			}
			for _, mw := range call.Args {
				group.protected = group.protected || invoiceSelector(mw, "authService", "RequireAuth")
			}
			scopes[id.Name] = group
		case *ast.ExprStmt:
			call, ok := stmt.X.(*ast.CallExpr)
			if !ok {
				return false
			}
			method, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || method.Sel.Name != "Mount" {
				return false
			}
			owner, ok := method.X.(*ast.Ident)
			if !ok {
				return false
			}
			group, known := scopes[owner.Name]
			if !known && owner.Name != root {
				return false
			}
			for _, arg := range call.Args {
				provider, ok := arg.(*ast.CallExpr)
				if !ok {
					return false
				}
				if invoiceSelector(provider.Fun, "invoicesController", "Routes") {
					if mounted || !group.api || !group.protected {
						return false
					}
					mounted = true
				}
			}
		case *ast.ReturnStmt:
			if i != len(body)-2 || len(stmt.Results) != 1 {
				return false
			}
			call, ok := stmt.Results[0].(*ast.CallExpr)
			return ok && invoiceSelector(call.Fun, root, "Groups") && mounted
		default:
			return false
		}
	}
	return false
}

// invoiceSelector recognizes a direct selector without matching comments or nested call arguments.
func invoiceSelector(expr ast.Expr, owner, method string) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != method {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == owner
}
