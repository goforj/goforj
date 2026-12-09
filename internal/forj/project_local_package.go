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

// localPackageDeclares recognizes owner APIs across source files without depending on the renderer's platform or build tags.
func (w projectRenderWorkspace) localPackageDeclares(directory string, names ...string) (bool, error) {
	declared, err := w.localPackageDeclarations(directory)
	for _, name := range names {
		if declared[name] {
			return true, nil
		}
	}
	return false, err
}

// localPackageDeclarations collects package-level names so a renderer can resolve several owner helpers in one scan.
func (w projectRenderWorkspace) localPackageDeclarations(directory string) (map[string]bool, error) {
	entries, err := w.readDir(directory)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	found := make(map[string]bool)
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		path := filepath.Join(directory, name)
		info, err := w.stat(path)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("inspect local package: %s is not a regular file", path)
		}
		source, err := w.readFile(path)
		if err != nil {
			return nil, err
		}
		if hasIgnoredGoBuildTag(source) {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, source, parser.SkipObjectResolution)
		if err != nil {
			return nil, fmt.Errorf("inspect local package %s: %w", path, err)
		}
		if file.Name.Name == "main" {
			continue
		}
		for _, declaration := range file.Decls {
			switch declaration := declaration.(type) {
			case *ast.FuncDecl:
				if declaration.Recv == nil {
					found[declaration.Name.Name] = true
				}
			case *ast.GenDecl:
				for _, specification := range declaration.Specs {
					switch specification := specification.(type) {
					case *ast.TypeSpec:
						found[specification.Name.Name] = true
					case *ast.ValueSpec:
						for _, name := range specification.Names {
							found[name.Name] = true
						}
					}
				}
			}
		}
	}
	return found, nil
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
