package forj

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/scanner"
	"go/token"
	"os"
	"path/filepath"
	"strings"
)

// localPackageSymbols separates callable production helpers from names reserved by same-package tests.
type localPackageSymbols struct {
	production map[string]bool
	reserved   map[string]bool
}

// localPackageDeclares recognizes owner APIs across source files without depending on the renderer's platform or build tags.
func (w projectRenderWorkspace) localPackageDeclares(directory string, names ...string) (bool, error) {
	declared, err := w.localPackageDeclarations(directory)
	if err != nil {
		return false, err
	}
	for _, name := range names {
		if declared[name] {
			return true, nil
		}
	}
	return false, nil
}

// localPackageDeclarations collects production names without selecting test-only helpers.
func (w projectRenderWorkspace) localPackageDeclarations(directory string) (map[string]bool, error) {
	symbols, err := w.inspectLocalPackage(directory, "", "")
	return symbols.production, err
}

// inspectLocalPackage reserves production and same-package test names, excluding the file about to be regenerated.
func (w projectRenderWorkspace) inspectLocalPackage(directory, testPackage, replacingFile string) (localPackageSymbols, error) {
	entries, err := w.readDir(directory)
	if os.IsNotExist(err) {
		return localPackageSymbols{}, nil
	}
	if err != nil {
		return localPackageSymbols{}, err
	}
	symbols := localPackageSymbols{production: make(map[string]bool), reserved: make(map[string]bool)}
	for _, entry := range entries {
		name := entry.Name()
		isTest := strings.HasSuffix(name, "_test.go")
		if name == replacingFile || entry.IsDir() || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || !strings.HasSuffix(name, ".go") || (isTest && testPackage == "") {
			continue
		}
		path := filepath.Join(directory, name)
		info, err := w.stat(path)
		if err != nil {
			return localPackageSymbols{}, err
		}
		if !info.Mode().IsRegular() {
			return localPackageSymbols{}, fmt.Errorf("inspect local package: %s is not a regular file", path)
		}
		source, err := w.readFile(path)
		if err != nil {
			return localPackageSymbols{}, err
		}
		if hasIgnoredGoBuildTag(source) {
			continue
		}
		if isTest {
			file, err := parser.ParseFile(token.NewFileSet(), path, source, parser.PackageClauseOnly)
			if err != nil && replacingFile == "" {
				return localPackageSymbols{}, fmt.Errorf("inspect local package %s: %w", path, err)
			}
			if file.Name.Name != testPackage {
				continue
			}
		}
		// Import naming can use a partial syntax tree while the owner is editing another file.
		file, err := parser.ParseFile(token.NewFileSet(), path, source, parser.SkipObjectResolution)
		if err != nil && replacingFile == "" {
			return localPackageSymbols{}, fmt.Errorf("inspect local package %s: %w", path, err)
		}
		if file.Name.Name == "main" {
			continue
		}
		declare := func(name string) {
			symbols.reserved[name] = true
			if !isTest {
				symbols.production[name] = true
			}
		}
		for _, declaration := range file.Decls {
			switch declaration := declaration.(type) {
			case *ast.FuncDecl:
				if declaration.Recv == nil {
					declare(declaration.Name.Name)
				}
			case *ast.GenDecl:
				for _, specification := range declaration.Specs {
					switch specification := specification.(type) {
					case *ast.TypeSpec:
						declare(specification.Name.Name)
					case *ast.ValueSpec:
						for _, name := range specification.Names {
							declare(name.Name)
						}
					}
				}
			}
		}
	}
	return symbols, nil
}

// hasIgnoredGoBuildTag excludes conventional standalone generator files while retaining platform-specific owner sources.
func hasIgnoredGoBuildTag(source []byte) bool {
	file := token.NewFileSet().AddFile("", -1, len(source))
	var lexer scanner.Scanner
	lexer.Init(file, source, nil, scanner.ScanComments)
	legacyEnd := -1
	for {
		position, kind, text := lexer.Scan()
		if kind != token.COMMENT {
			if legacyEnd >= 0 {
				header := bytes.ReplaceAll(source[legacyEnd:file.Offset(position)], []byte("\r\n"), []byte("\n"))
				return bytes.Contains(header, []byte("\n\n"))
			}
			return false
		}
		if !constraint.IsGoBuild(text) && !constraint.IsPlusBuild(text) {
			continue
		}
		expression, err := constraint.Parse(text)
		if err != nil {
			continue
		}
		tag, ignored := expression.(*constraint.TagExpr)
		ignored = ignored && tag.Tag == "ignore"
		if constraint.IsGoBuild(text) {
			return ignored
		}
		if ignored {
			legacyEnd = file.Offset(position) + len(text)
		}
	}
}

// localPackageMarker preserves a legacy filename without selecting ignored scripts or non-importable commands.
func (w projectRenderWorkspace) localPackageMarker(path string) (bool, error) {
	info, err := w.stat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, nil
	}
	source, err := w.readFile(path)
	if err != nil {
		return false, err
	}
	if hasIgnoredGoBuildTag(source) {
		return false, nil
	}
	file, err := parser.ParseFile(token.NewFileSet(), path, source, parser.PackageClauseOnly)
	if err != nil {
		return false, fmt.Errorf("inspect local package %s: %w", path, err)
	}
	return file.Name.Name != "main", nil
}
