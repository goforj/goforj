// Package dbscaffold lets generators and App commands inspect database capabilities without importing project templates.
package dbscaffold

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
)

// HasScopedConnections reports whether the installed database scaffold declares transaction-aware accessors.
// A missing scaffold returns a filesystem error so callers can distinguish a fresh Project.
func HasScopedConnections(root string) (bool, error) {
	path := filepath.Join(root, "internal", "resources", "database", "connections.go")
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
	if err != nil {
		return false, err
	}
	for _, decl := range file.Decls {
		group, ok := decl.(*ast.GenDecl)
		if !ok || group.Tok != token.TYPE {
			continue
		}
		for _, spec := range group.Specs {
			if spec.(*ast.TypeSpec).Name.Name == "ScopedConnections" {
				return true, nil
			}
		}
	}
	return false, nil
}
