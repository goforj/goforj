package makecmd

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"
)

// editControllerMount updates the parameter and mount together, preserving the owner's choice of middleware on retries.
func editControllerMount(source, param, pkg string, remove bool) ([]string, bool, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "routes.go", source, parser.ParseComments)
	if err != nil {
		return nil, false, err
	}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Name.Name != "ProvideRoutes" || fn.Body == nil {
			continue
		}
		root := routeMapRoot(file, fn)
		if root == "" {
			continue
		}
		var comments ast.CommentMap
		if remove {
			comments = ast.NewCommentMap(fset, file, file.Comments)
		}
		source, err = updateMountedParameter(fset, file, source, fn, root, param, pkg, remove)
		if err != nil {
			return nil, true, err
		}
		if !remove {
			return strings.Split(source, "\n"), true, nil
		}
		file.Comments = comments.Filter(file).Comments()
		var out bytes.Buffer
		if err := format.Node(&out, fset, file); err != nil {
			return nil, true, err
		}
		return strings.Split(out.String(), "\n"), true, nil
	}
	return nil, false, nil
}

// routeMapRoot identifies the map by its declared library type, independent of local names.
func routeMapRoot(file *ast.File, fn *ast.FuncDecl) string {
	qualifier := ""
	for _, imp := range file.Imports {
		if path, _ := strconv.Unquote(imp.Path.Value); path == "github.com/goforj/web" {
			qualifier = "web"
			if imp.Name != nil {
				qualifier = imp.Name.Name
			}
		}
	}
	for _, stmt := range fn.Body.List {
		decl, ok := stmt.(*ast.DeclStmt)
		if !ok {
			continue
		}
		gen, ok := decl.Decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.VAR {
			continue
		}
		for _, entry := range gen.Specs {
			spec, ok := entry.(*ast.ValueSpec)
			if !ok || len(spec.Names) != 1 {
				continue
			}
			if routeSelector(spec.Type, qualifier, "RouteMap") {
				return spec.Names[0].Name
			}
		}
	}
	return ""
}

// routeSelector matches a direct selector without depending on formatting around the dot.
func routeSelector(expr ast.Expr, receiver, member string) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != member {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == receiver
}

// updateMountedParameter keeps controller registration idempotent even after a mount is moved into an authenticated scope.
func updateMountedParameter(fset *token.FileSet, file *ast.File, source string, fn *ast.FuncDecl, root, param, pkg string, remove bool) (string, error) {
	var field *ast.Field
	for _, candidate := range fn.Type.Params.List {
		for _, name := range candidate.Names {
			if name.Name == param {
				pointer, ok := candidate.Type.(*ast.StarExpr)
				if !ok || !routeSelector(pointer.X, pkg, "Controller") {
					return "", fmt.Errorf("ProvideRoutes already uses parameter %s for another dependency", param)
				}
				field = candidate
			}
		}
	}
	found := false
	unusedScopes := map[string]bool{}
	var statements []ast.Stmt
	for _, statement := range fn.Body.List {
		call := controllerMountCall(statement)
		if call != nil {
			before := len(call.Args)
			call.Args = slices.DeleteFunc(call.Args, func(arg ast.Expr) bool {
				invoke, ok := arg.(*ast.CallExpr)
				match := ok && len(invoke.Args) == 0 && routeSelector(invoke.Fun, param, "Routes")
				found = found || match
				return remove && match
			})
			if before > 0 && len(call.Args) == 0 {
				method := call.Fun.(*ast.SelectorExpr)
				if owner, ok := method.X.(*ast.Ident); ok {
					unusedScopes[owner.Name] = true
				}
				continue
			}
		}
		statements = append(statements, statement)
	}
	fn.Body.List = statements
	if remove {
		pruneEmptyMountScopes(fn, unusedScopes)
		if field != nil {
			stillUsed := false
			ast.Inspect(fn.Body, func(node ast.Node) bool {
				id, ok := node.(*ast.Ident)
				stillUsed = stillUsed || ok && id.Name == param
				return !stillUsed
			})
			if stillUsed || len(field.Names) != 1 {
				return "", fmt.Errorf("remove custom uses of %s in ProvideRoutes first", param)
			}
			fn.Type.Params.List = slices.DeleteFunc(fn.Type.Params.List, func(f *ast.Field) bool { return f == field })
		}
		return source, nil
	}
	if !found {
		receiver, index, err := defaultMountDestination(fn, root)
		if err != nil {
			return "", err
		}
		// Insert after the preceding statement so the next section keeps its heading.
		end := fn.Body.List[index-1].End()
		for _, group := range file.Comments {
			if group.Pos() >= end && group.Pos() < fn.Body.List[index].Pos() && fset.Position(group.Pos()).Line == fset.Position(end).Line {
				end = group.End()
			}
		}
		offset := fset.Position(end).Offset
		source = source[:offset] + "\n\t" + receiver + ".Mount(" + param + ".Routes())" + source[offset:]
	}
	if field == nil {
		offset := fset.Position(fn.Type.Params.Opening).Offset + 1
		source = source[:offset] + "\n\t" + param + " *" + pkg + ".Controller," + source[offset:]
	}
	return source, nil
}

// pruneEmptyMountScopes removes scopes that lost their final use with the deleted mount.
func pruneEmptyMountScopes(fn *ast.FuncDecl, candidates map[string]bool) {
	for i := len(fn.Body.List) - 1; i >= 0; i-- {
		assign, ok := fn.Body.List[i].(*ast.AssignStmt)
		if !ok || assign.Tok != token.DEFINE || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
			continue
		}
		id, ok := assign.Lhs[0].(*ast.Ident)
		if !ok || !candidates[id.Name] {
			continue
		}
		used := false
		for _, stmt := range fn.Body.List[i+1:] {
			ast.Inspect(stmt, func(node ast.Node) bool {
				ref, ok := node.(*ast.Ident)
				used = used || ok && ref.Obj == id.Obj
				return !used
			})
		}
		if used {
			continue
		}
		call, ok := assign.Rhs[0].(*ast.CallExpr)
		if !ok {
			continue
		}
		method, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || (method.Sel.Name != "Group" && method.Sel.Name != "With") {
			continue
		}
		if parent, ok := method.X.(*ast.Ident); ok {
			candidates[parent.Name] = true
		}
		fn.Body.List = slices.Delete(fn.Body.List, i, i+1)
	}
}

// controllerMountCall locates a mount statement independently of its receiver's local name.
func controllerMountCall(statement ast.Stmt) *ast.CallExpr {
	expr, ok := statement.(*ast.ExprStmt)
	if !ok {
		return nil
	}
	call, ok := expr.X.(*ast.CallExpr)
	if !ok {
		return nil
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Mount" {
		return nil
	}
	return call
}

// defaultMountDestination selects the unprotected API group, or the root for a root-mounted App.
func defaultMountDestination(fn *ast.FuncDecl, root string) (string, int, error) {
	apiName, apiIndex := "", -1
	soleName, soleIndex, groups := "", -1, 0
	hasGroups := false
	ast.Inspect(fn.Body, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if ok && routeSelector(call.Fun, root, "Group") {
			hasGroups = true
		}
		return true
	})
	for i, stmt := range fn.Body.List {
		assign, ok := stmt.(*ast.AssignStmt)
		if !ok || assign.Tok != token.DEFINE || len(assign.Rhs) != 1 || len(assign.Lhs) != 1 {
			continue
		}
		call, ok := assign.Rhs[0].(*ast.CallExpr)
		id, named := assign.Lhs[0].(*ast.Ident)
		if !ok || !named || !routeSelector(call.Fun, root, "Group") || len(call.Args) != 1 {
			continue
		}
		literal, ok := call.Args[0].(*ast.BasicLit)
		if !ok {
			continue
		}
		prefix, err := strconv.Unquote(literal.Value)
		if err != nil {
			continue
		}
		groups++
		soleName, soleIndex = id.Name, i+1
		if prefix != "/api/v1" {
			continue
		}
		if apiName != "" {
			return "", 0, fmt.Errorf("multiple /api/v1 groups in ProvideRoutes; select a single public mount destination")
		}
		apiName, apiIndex = id.Name, i+1
	}
	if apiName != "" {
		return apiName, apiIndex, nil
	}
	if groups == 1 {
		return soleName, soleIndex, nil
	}
	if !hasGroups && len(fn.Body.List) > 0 {
		last := len(fn.Body.List) - 1
		if ret, ok := fn.Body.List[last].(*ast.ReturnStmt); ok && len(ret.Results) == 1 {
			call, ok := ret.Results[0].(*ast.CallExpr)
			if ok && routeSelector(call.Fun, root, "Groups") {
				return root, last, nil
			}
		}
	}
	return "", 0, fmt.Errorf("cannot identify the public mount in ProvideRoutes; declare a group for /api/v1 or register the controller manually")
}
