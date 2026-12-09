package forj

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// localPackageDeclares recognizes owner APIs across source files without depending on the renderer's platform or build tags.
func (w projectRenderWorkspace) localPackageDeclares(directory string, names ...string) (bool, error) {
	entries, err := w.readDir(directory)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	found := false
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		path := filepath.Join(directory, name)
		info, err := w.stat(path)
		if err != nil {
			return false, err
		}
		if !info.Mode().IsRegular() {
			return false, fmt.Errorf("inspect local package: %s is not a regular file", path)
		}
		source, err := w.readFile(path)
		if err != nil {
			return false, err
		}
		if hasIgnoredGoBuildTag(source) {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, source, parser.SkipObjectResolution)
		if err != nil {
			return false, fmt.Errorf("inspect local package %s: %w", path, err)
		}
		if file.Name.Name == "main" {
			continue
		}
		for _, declaration := range file.Decls {
			switch declaration := declaration.(type) {
			case *ast.FuncDecl:
				if declaration.Recv == nil && slices.Contains(names, declaration.Name.Name) {
					found = true
				}
			case *ast.GenDecl:
				for _, specification := range declaration.Specs {
					switch specification := specification.(type) {
					case *ast.TypeSpec:
						found = found || slices.Contains(names, specification.Name.Name)
					case *ast.ValueSpec:
						for _, name := range specification.Names {
							found = found || slices.Contains(names, name.Name)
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
	for _, line := range bytes.Split(source, []byte{'\n'}) {
		line := strings.TrimSpace(string(line))
		if strings.HasPrefix(line, "package ") {
			break
		}
		if !constraint.IsGoBuild(line) && !constraint.IsPlusBuild(line) {
			continue
		}
		expression, err := constraint.Parse(line)
		if err != nil {
			continue
		}
		if tag, ok := expression.(*constraint.TagExpr); ok && tag.Tag == "ignore" {
			return true
		}
	}
	return false
}
