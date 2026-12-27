package mcp

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"strings"
)

// dataAccessWarnings samples application call sites only on explicit database validation requests.
// Selector names are evidence for review, not proof of a database/sql receiver.
func dataAccessWarnings(root string) []string {
	project, err := os.OpenRoot(root)
	if err != nil {
		return nil
	}
	defer project.Close()
	var sites []string
	total := 0
	err = fs.WalkDir(project.FS(), "internal", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			switch path {
			case "internal/resources", "internal/testing", "internal/runtime":
				return fs.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		body, err := project.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Contains(body, []byte("QueryContext")) &&
			!bytes.Contains(body, []byte("QueryRowContext")) &&
			!bytes.Contains(body, []byte("ExecContext")) {
			return nil
		}
		positions := token.NewFileSet()
		file, err := parser.ParseFile(positions, path, body, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil || ast.IsGenerated(file) {
			return nil
		}
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			method, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			switch method.Sel.Name {
			case "QueryContext", "QueryRowContext", "ExecContext":
				total++
				if len(sites) < 5 {
					sites = append(sites, positions.PositionFor(method.Sel.Pos(), false).String())
				}
			}
			return true
		})
		return nil
	})
	var warnings []string
	if total > 0 {
		warnings = append(warnings, fmt.Sprintf("Review %d possible direct SQL calls under internal/ for generated ORM alternatives. Examples include %s.", total, strings.Join(sites, ", ")))
	}
	if err != nil && !os.IsNotExist(err) {
		warnings = append(warnings, "Atlas could not inspect all application files for direct SQL calls.")
	}
	return warnings
}
