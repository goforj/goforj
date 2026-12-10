package lighthouse

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"goforj.dev/str/v3"
	"golang.org/x/tools/go/packages"
)

type editorSymbolLocation struct {
	path string
	line int
}

type editorSymbolResult struct {
	location editorSymbolLocation
	found    bool
}

type editorSymbolStatus struct {
	Symbol string `json:"symbol"`
	Exists bool   `json:"exists"`
}

type editorSymbolCheckRequest struct {
	Symbols []string `json:"symbols"`
}

type editorService struct {
	vscodeCommand string
	golandCommand string
	projectRoot   string

	cacheMu     sync.RWMutex
	symbolCache map[string]editorSymbolResult
}

var defaultEditorService = newEditorService()

// editorRequest describes the payload received from the UI when launching an editor.
type editorRequest struct {
	Path   string `json:"path"`
	Line   int    `json:"line"`
	Target string `json:"target"`
	Symbol string `json:"symbol"`
}

// newEditorService scopes symbol lookup and editor selection to the current Project.
func newEditorService() *editorService {
	return &editorService{
		vscodeCommand: resolveEditorCommand("LIGHTHOUSE_VSCODE_CMD", "code"),
		golandCommand: resolveEditorCommand("LIGHTHOUSE_GOLAND_CMD", "goland"),
		projectRoot:   resolveProjectRoot(),
		symbolCache:   map[string]editorSymbolResult{},
	}
}

// resolveEditorCommand preferents an env-backed editor command before falling back.
func resolveEditorCommand(envKey, fallback string) string {
	value := strings.TrimSpace(os.Getenv(envKey))
	if value == "" {
		return fallback
	}
	return value
}

// resolveProjectRoot locates the Go module root for relative path resolution.
func resolveProjectRoot() string {
	root, err := os.Getwd()
	if err != nil {
		return "."
	}
	if modRoot := findModuleRoot(root); modRoot != "" {
		return modRoot
	}
	return root
}

// findModuleRoot walks upstream looking for go.mod to anchor the module root.
func findModuleRoot(start string) string {
	dir := start
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

// findGoLandBinary probes known GoLand installs and CLI helpers.
func findGoLandBinary() (string, error) {
	candidates := []string{
		os.Getenv("LIGHTHOUSE_GOLAND_CMD"),
		filepath.Join(os.Getenv("HOME"),
			"Applications/JetBrains Toolbox/GoLand.app/Contents/MacOS/goland"),
		"/Applications/JetBrains Toolbox/GoLand.app/Contents/MacOS/goland",
	}

	for _, c := range candidates {
		if c == "" {
			continue
		}
		if _, err := os.Stat(c); err == nil {
			return c, nil
		}
	}

	if p, err := exec.LookPath("goland"); err == nil {
		return p, nil
	}

	return "", fmt.Errorf("GoLand binary not found (set LIGHTHOUSE_GOLAND_CMD)")
}

// launch opens the requested file or symbol in the configured editor.
func (s *editorService) launch(payload editorRequest) error {
	line := payload.Line
	if line <= 0 {
		line = 1
	}
	path := strings.TrimSpace(payload.Path)
	symbol := strings.TrimSpace(payload.Symbol)
	if path == "" && symbol != "" {
		resolvedPath, resolvedLine, err := s.resolveSymbolLocation(symbol)
		if err != nil {
			return err
		}
		path = resolvedPath
		line = resolvedLine
	}
	if path == "" {
		return fmt.Errorf("missing path or symbol")
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(s.projectRoot, path)
	}
	path = filepath.Clean(path)
	target := str.Of(payload.Target).TrimSpace().ToLower().String()
	var cmd *exec.Cmd
	fmt.Printf(
		"[Lighthouse] launching editor (target=%s) projectRoot=%s path=%s line=%d symbol=%s\n",
		target,
		s.projectRoot,
		path,
		line,
		symbol,
	)
	if target == "goland" {
		cmdName := s.golandCommand
		args := []string{"--line", fmt.Sprintf("%d", line), path}
		if runtime.GOOS == "darwin" {
			if _, err := exec.LookPath(cmdName); err != nil {
				const defaultGoLand = "/Applications/GoLand.app/Contents/MacOS/goland"
				if _, statErr := os.Stat(defaultGoLand); statErr == nil {
					cmdName = defaultGoLand
				} else {
					cmdName = "open"
					args = []string{"-a", "GoLand", "-n", s.projectRoot, "--args", "--line", fmt.Sprintf("%d", line), path}
				}
			}
		} else {
			args = append([]string{s.projectRoot}, args...)
		}
		cmd = exec.Command(cmdName, args...)
	} else {
		cmdName := s.vscodeCommand
		args := []string{"--reuse-window", "--goto", fmt.Sprintf("%s:%d", path, line)}
		if runtime.GOOS == "darwin" {
			if _, err := exec.LookPath(cmdName); err != nil {
				const defaultCode = "/Applications/Visual Studio Code.app/Contents/Resources/app/bin/code"
				if _, statErr := os.Stat(defaultCode); statErr == nil {
					cmdName = defaultCode
				} else {
					cmdName = "open"
					args = []string{"-a", "Visual Studio Code", "--args", "--goto", fmt.Sprintf("%s:%d", path, line)}
				}
			}
		} else {
			args = append(args, "--folder-uri", fmt.Sprintf("file://%s", s.projectRoot))
		}
		cmd = exec.Command(cmdName, args...)
	}
	cmd.Dir = s.projectRoot
	return cmd.Start()
}

// validateSymbols checks each distinct requested editor link against the Project.
func (s *editorService) validateSymbols(symbols []string) []editorSymbolStatus {
	results := make([]editorSymbolStatus, 0, len(symbols))
	seen := make(map[string]struct{}, len(symbols))
	for _, raw := range symbols {
		symbol := str.Of(raw).TrimPrefix("#").TrimSpace().String()
		if symbol == "" {
			continue
		}
		if _, ok := seen[symbol]; ok {
			continue
		}
		seen[symbol] = struct{}{}
		_, _, err := s.resolveSymbolLocation(symbol)
		results = append(results, editorSymbolStatus{
			Symbol: symbol,
			Exists: err == nil,
		})
	}
	return results
}

// resolveSymbolLocation caches locations to avoid scanning the Project on every editor request.
func (s *editorService) resolveSymbolLocation(symbol string) (string, int, error) {
	trimmed := strings.TrimSpace(symbol)
	if strings.HasPrefix(trimmed, "#") {
		trimmed = strings.TrimPrefix(trimmed, "#")
	}
	if trimmed == "" {
		return "", 0, fmt.Errorf("empty symbol")
	}
	s.cacheMu.RLock()
	if cached, ok := s.symbolCache[trimmed]; ok {
		s.cacheMu.RUnlock()
		if !cached.found {
			return "", 0, fmt.Errorf("symbol %q not found", trimmed)
		}
		return cached.location.path, cached.location.line, nil
	}
	s.cacheMu.RUnlock()

	path, line, err := s.findSymbol(trimmed)
	if err != nil {
		s.cacheMu.Lock()
		s.symbolCache[trimmed] = editorSymbolResult{found: false}
		s.cacheMu.Unlock()
		return "", 0, err
	}

	s.cacheMu.Lock()
	s.symbolCache[trimmed] = editorSymbolResult{
		location: editorSymbolLocation{path: path, line: line},
		found:    true,
	}
	s.cacheMu.Unlock()
	return path, line, nil
}

// findSymbol resolves a qualified function or method in the Project's Go sources.
func (s *editorService) findSymbol(symbol string) (string, int, error) {
	parts := strings.Split(symbol, ".")
	if len(parts) < 2 {
		return "", 0, fmt.Errorf("invalid symbol %q", symbol)
	}
	pkgName := parts[0]
	funcName := parts[len(parts)-1]
	typeName := ""
	if len(parts) > 2 {
		typeName = strings.Join(parts[1:len(parts)-1], ".")
	}

	cfg := &packages.Config{
		Mode: packages.NeedName | packages.NeedSyntax,
		Dir:  s.projectRoot,
	}
	pkgs, err := packages.Load(cfg, "./...")
	if err != nil {
		return "", 0, fmt.Errorf("unable to load packages: %w", err)
	}
	for _, pkg := range pkgs {
		if !packageMatches(pkg, pkgName) {
			continue
		}
		if pos := findFunctionPosition(pkg, typeName, funcName); pos != nil {
			return pos.Filename, pos.Line, nil
		}
	}
	if loc, err := s.scanSymbolFiles(pkgName, typeName, funcName); err == nil {
		return loc.path, loc.line, nil
	}
	return "", 0, fmt.Errorf("symbol %q not found", symbol)
}

// packageMatches checks if a package corresponds to the requested symbol package.
func packageMatches(pkg *packages.Package, symbolPkg string) bool {
	if pkg == nil {
		return false
	}
	if pkg.Name == symbolPkg || symbolPkg == "" {
		return true
	}
	if symbolPkg != "" && strings.HasSuffix(pkg.PkgPath, "/"+symbolPkg) {
		return true
	}
	return false
}

type scanLocation struct {
	path string
	line int
}

// scanSymbolFiles locates a declaration in the Project's Go syntax trees.
func (s *editorService) scanSymbolFiles(pkgName, typeName, funcName string) (*scanLocation, error) {
	fset := token.NewFileSet()
	var found *scanLocation
	err := filepath.WalkDir(s.projectRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d == nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, parser.AllErrors)
		if err != nil {
			return nil
		}
		if pkgName != "" && file.Name != nil && file.Name.Name != pkgName {
			return nil
		}
		for _, decl := range file.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Name == nil || fd.Name.Name != funcName {
				continue
			}
			if typeName == "" || methodMatchesType(fd, typeName) {
				pos := fset.Position(fd.Pos())
				found = &scanLocation{path: path, line: pos.Line}
				return io.EOF
			}
		}
		return nil
	})
	if err == io.EOF {
		err = nil
	}
	if found == nil && err == nil {
		err = fmt.Errorf("symbol %q not found", funcName)
	}
	return found, err
}

// findFunctionPosition returns the token position for a matching function declaration.
func findFunctionPosition(pkg *packages.Package, typeName, funcName string) *token.Position {
	for _, file := range pkg.Syntax {
		for _, decl := range file.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Name == nil || fd.Name.Name != funcName {
				continue
			}
			if typeName == "" {
				pos := pkg.Fset.Position(fd.Pos())
				return &pos
			}
			if methodMatchesType(fd, typeName) {
				pos := pkg.Fset.Position(fd.Pos())
				return &pos
			}
		}
	}
	return nil
}

// methodMatchesType checks whether a function receiver matches the requested type.
func methodMatchesType(fd *ast.FuncDecl, typeName string) bool {
	if fd.Recv == nil {
		return false
	}
	for _, field := range fd.Recv.List {
		if receiverMatches(field.Type, typeName) {
			return true
		}
	}
	return false
}

// receiverMatches inspects receiver expressions for a type name match.
func receiverMatches(expr ast.Expr, typeName string) bool {
	switch node := expr.(type) {
	case *ast.Ident:
		return node.Name == typeName
	case *ast.StarExpr:
		return receiverMatches(node.X, typeName)
	case *ast.SelectorExpr:
		if qual, ok := node.X.(*ast.Ident); ok {
			return node.Sel.Name == typeName || qual.Name == typeName
		}
		return node.Sel.Name == typeName
	default:
		return false
	}
}
