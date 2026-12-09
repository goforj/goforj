package apiindex

import (
	"go/ast"
	"go/token"
	"strings"
)

// routeProviderReturnsPolicy checks the generated mount shape first and also accepts older App providers.
func routeProviderReturnsPolicy(fn *ast.FuncDecl, imports map[string]string, target string) bool {
	return returnedMountUses(fn, imports, target) || functionReturnsExpression(fn.Body.List, target)
}

// returnedMountUses checks whether an exact policy expression reaches a mount on the returned route map.
// The indexer separately resolves each mount to operations before applying a source-scoped security rule.
func returnedMountUses(fn *ast.FuncDecl, imports map[string]string, target string) bool {
	body := fn.Body.List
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
	if !ok || len(spec.Names) != 1 || len(spec.Values) != 0 || !sourcePolicySelectorIs(spec.Type, imports, "github.com/goforj/web", "RouteMap") {
		return false
	}
	root := spec.Names[0].Name
	ret, ok := body[len(body)-1].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return false
	}
	result, ok := ret.Results[0].(*ast.CallExpr)
	if !ok || !mountSelectorMatches(result.Fun, root, "Groups") || len(result.Args) != 0 {
		return false
	}

	receiver, member, ok := strings.Cut(target, ".")
	if !ok {
		return false
	}
	scopes := map[string]bool{}
	mounted := false
	for _, statement := range body[1 : len(body)-1] {
		switch stmt := statement.(type) {
		case *ast.AssignStmt:
			if stmt.Tok != token.DEFINE || len(stmt.Lhs) != 1 || len(stmt.Rhs) != 1 {
				return false
			}
			name, ok := stmt.Lhs[0].(*ast.Ident)
			if !ok {
				return false
			}
			uses, ok := mountScopeUses(stmt.Rhs[0], root, scopes, receiver, member)
			if !ok {
				return false
			}
			scopes[name.Name] = uses
		case *ast.ExprStmt:
			call, ok := stmt.X.(*ast.CallExpr)
			if !ok {
				return false
			}
			method, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || method.Sel.Name != "Mount" {
				return false
			}
			uses, ok := mountScopeUses(method.X, root, scopes, receiver, member)
			if !ok {
				return false
			}
			if len(call.Args) > 0 && uses {
				mounted = true
			}
			for _, arg := range call.Args {
				provider, ok := arg.(*ast.CallExpr)
				if ok && mountSelectorMatches(provider.Fun, receiver, member) {
					mounted = true
				}
			}
		default:
			return false
		}
	}
	return mounted
}

// mountScopeUses traces middleware through derived scopes without attributing unused siblings to a mount.
func mountScopeUses(expr ast.Expr, root string, scopes map[string]bool, receiver, member string) (bool, bool) {
	if id, ok := expr.(*ast.Ident); ok {
		if id.Name == root {
			return false, true
		}
		uses, known := scopes[id.Name]
		return uses, known
	}
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false, false
	}
	if mountSelectorMatches(call.Fun, root, "Group") && len(call.Args) == 1 {
		return false, true
	}
	method, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || method.Sel.Name != "With" {
		return false, false
	}
	uses, known := mountScopeUses(method.X, root, scopes, receiver, member)
	for _, arg := range call.Args {
		uses = uses || mountSelectorMatches(arg, receiver, member)
	}
	return uses, known
}

// mountSelectorMatches compares a parameter or route map method directly on the syntax tree.
func mountSelectorMatches(expr ast.Expr, receiver, member string) bool {
	method, ok := expr.(*ast.SelectorExpr)
	if !ok || method.Sel.Name != member {
		return false
	}
	id, ok := method.X.(*ast.Ident)
	return ok && id.Name == receiver
}
