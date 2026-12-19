package atlas

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	atlasproject "goforj.dev/internal/atlas/project"
	"goforj.dev/project"
	"golang.org/x/mod/modfile"
)

// discoverSchedules combines manual registrations with the handlers wired into each App.
func discoverSchedules(root string, apps []atlasproject.App) map[string][]string {
	result := discoverAppSymbols(root, apps, "schedules.go", scheduleNamePattern, strings.TrimSpace)
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return result
	}
	module := modfile.ModulePath(data)
	if module == "" {
		return result
	}
	for _, app := range apps {
		path := filepath.Join(root, project.AppForName(app.Name).AppDir, "wire", "inject_schedules_app.go")
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			continue
		}
		for dir, types := range schedulePackages(file, module) {
			entries, _ := os.ReadDir(filepath.Join(root, dir))
			for _, entry := range entries {
				if !strings.HasSuffix(entry.Name(), "_schedule.go") {
					continue
				}
				source, err := parser.ParseFile(token.NewFileSet(), filepath.Join(root, dir, entry.Name()), nil, parser.SkipObjectResolution)
				if err != nil {
					continue
				}
				for _, decl := range source.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Recv == nil || fn.Body == nil {
						continue
					}
					receiver, ok := fn.Recv.List[0].Type.(*ast.StarExpr)
					if !ok || !types[astName(receiver.X)] {
						continue
					}
					if name := scheduleLiteral(fn); name != "" {
						if result == nil {
							result = map[string][]string{}
						}
						result[app.Name] = append(result[app.Name], name)
					}
				}
			}
		}
		if len(result[app.Name]) > 0 {
			result[app.Name] = uniqueSorted(result[app.Name])
		}
	}
	return result
}

// schedulePackages limits discovery to local handler types in the selected Wire provider.
func schedulePackages(file *ast.File, module string) map[string]map[string]bool {
	imports := map[string]string{}
	for _, spec := range file.Imports {
		path, _ := strconv.Unquote(spec.Path.Value)
		dir, local := strings.CutPrefix(path, module+"/")
		if !local || !filepath.IsLocal(dir) {
			continue
		}
		name := filepath.Base(dir)
		if spec.Name != nil {
			name = spec.Name.Name
		}
		imports[name] = dir
	}
	packages := map[string]map[string]bool{}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "ProvideAppSchedules" {
			continue
		}
		registered := registeredScheduleParams(fn, imports)
		for _, param := range fn.Type.Params.List {
			if !slices.ContainsFunc(param.Names, func(id *ast.Ident) bool { return registered[id.Name] }) {
				continue
			}
			ptr, ok := param.Type.(*ast.StarExpr)
			if !ok {
				continue
			}
			ref, ok := ptr.X.(*ast.SelectorExpr)
			if !ok {
				continue
			}
			if dir := imports[astName(ref.X)]; dir != "" {
				if packages[dir] == nil {
					packages[dir] = map[string]bool{}
				}
				packages[dir][ref.Sel.Name] = true
			}
		}
	}
	return packages
}

// registeredScheduleParams counts only handlers returned in the App collection.
// A Wire provider can also receive dependencies that never run on a schedule.
func registeredScheduleParams(fn *ast.FuncDecl, imports map[string]string) map[string]bool {
	names := map[string]bool{}
	if fn.Body == nil {
		return names
	}
	ast.Inspect(fn.Body, func(node ast.Node) bool {
		if _, nested := node.(*ast.FuncLit); nested {
			return false
		}
		ret, ok := node.(*ast.ReturnStmt)
		if !ok || len(ret.Results) != 1 {
			return true
		}
		for _, arg := range scheduleCallArgs(ret.Results[0], "NewAppSchedules", imports) {
			if wrapped := scheduleCallArgs(arg, "Defined", imports); len(wrapped) == 1 {
				arg = wrapped[0]
			}
			if name := astName(arg); name != "" {
				names[name] = true
			}
		}
		return false
	})
	return names
}

// scheduleCallArgs recognizes calls through the runtime import, including local aliases.
func scheduleCallArgs(expr ast.Expr, method string, imports map[string]string) []ast.Expr {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return nil
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != method || imports[astName(sel.X)] != "internal/schedules" {
		return nil
	}
	return call.Args
}

// astName leaves computed expressions unresolved during static discovery.
func astName(expr ast.Expr) string {
	if id, ok := expr.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}

// scheduleLiteral reads a static name from Define or a legacy Name method without running App code.
func scheduleLiteral(fn *ast.FuncDecl) string {
	var name, parameter string
	if fn.Name.Name == "Define" && len(fn.Type.Params.List) == 1 && len(fn.Type.Params.List[0].Names) == 1 {
		parameter = fn.Type.Params.List[0].Names[0].Name
	}
	ast.Inspect(fn.Body, func(node ast.Node) bool {
		var expr ast.Expr
		switch n := node.(type) {
		case *ast.FuncLit:
			return false
		case *ast.CallExpr:
			sel, ok := n.Fun.(*ast.SelectorExpr)
			if ok && parameter != "" && sel.Sel.Name == "Name" && len(n.Args) == 1 && scheduleReceiver(sel.X) == parameter {
				expr = n.Args[0]
			}
		case *ast.ReturnStmt:
			if fn.Name.Name == "Name" && len(n.Results) == 1 {
				expr = n.Results[0]
			}
		}
		if lit, ok := expr.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			name, _ = strconv.Unquote(lit.Value)
		}
		return true
	})
	return strings.TrimSpace(name)
}

// scheduleReceiver follows fluent calls back to the definition parameter.
func scheduleReceiver(expr ast.Expr) string {
	for {
		call, ok := expr.(*ast.CallExpr)
		if !ok {
			return astName(expr)
		}
		method, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return ""
		}
		expr = method.X
	}
}
