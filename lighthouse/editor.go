package lighthouse

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"goforj.dev/str/v3"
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

	// Let Go select buildable files without linking the package loader and type checker into every App.
	cmd := exec.Command("go", "list", "-e", "-json=Name,ImportPath,Dir,GoFiles,CgoFiles", "./...")
	cmd.Dir = s.projectRoot
	out, err := cmd.Output()
	if err != nil {
		return "", 0, fmt.Errorf("unable to load packages: %w", err)
	}
	loc, err := activeSymbolLocation(out, pkgName, typeName, funcName)
	if err != nil || loc.path != "" {
		return loc.path, loc.line, err
	}

	// Keep editor links into files outside the active build, including tests.
	err = filepath.WalkDir(s.projectRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(path, ".go") {
			if line := symbolLine(path, pkgName, typeName, funcName); line > 0 {
				loc = editorSymbolLocation{path: path, line: line}
				return filepath.SkipAll
			}
		}
		return nil
	})
	if err != nil || loc.path == "" {
		return "", 0, fmt.Errorf("symbol %q not found", symbol)
	}
	return loc.path, loc.line, nil
}

// activeSymbolLocation parses only matching packages from the stream of go list records.
func activeSymbolLocation(out []byte, pkgName, typeName, funcName string) (editorSymbolLocation, error) {
	dec := json.NewDecoder(bytes.NewReader(out))
	for dec.More() {
		var pkg struct {
			Name, ImportPath, Dir string
			GoFiles, CgoFiles     []string
		}
		if err := dec.Decode(&pkg); err != nil {
			return editorSymbolLocation{}, fmt.Errorf("decode editor package: %w", err)
		}
		if pkgName != "" && pkg.Name != pkgName && !strings.HasSuffix(pkg.ImportPath, "/"+pkgName) {
			continue
		}
		for _, name := range append(pkg.GoFiles, pkg.CgoFiles...) {
			path := filepath.Join(pkg.Dir, name)
			if line := symbolLine(path, "", typeName, funcName); line > 0 {
				return editorSymbolLocation{path: path, line: line}, nil
			}
		}
	}
	return editorSymbolLocation{}, nil
}

// symbolLine ignores unparseable files so a partially written source file cannot block other editor links.
func symbolLine(path, pkgName, typeName, funcName string) int {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
	if err != nil || (pkgName != "" && file.Name.Name != pkgName) {
		return 0
	}
	for _, decl := range file.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if ok && fd.Name.Name == funcName && (typeName == "" || methodMatchesType(fd, typeName)) {
			return fset.PositionFor(fd.Pos(), false).Line
		}
	}
	return 0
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
