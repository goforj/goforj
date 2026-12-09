package forj

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
)

// renderFingerprintAdapters replaces pristine SQL scaffolds together so application changes keep their matching tests.
func (p *ProjectRenderer) renderFingerprintAdapters() error {
	artifacts := []struct{ name, digest string }{
		{"fingerprinting.go", "01fca9c2906cd6ce698059ffc477951fa62a8d3a76f74371acef6cfe7b996526"},
		{"fingerprinting_test.go", "97458c9d034f381b9942b0770317be6e7b6b1e620a38a7f6cd4cbfe122d0e742"},
	}
	var templates []string
	declarations := map[string]string{}
	removed := map[string]string{}
	skip := func() {
		for _, artifact := range artifacts {
			p.stats.recordSkipped("internal/resources/database/" + artifact.name)
		}
	}
	for _, artifact := range artifacts {
		path := "internal/resources/database/" + artifact.name
		templates = append(templates, path+".tmpl")
		adapter, err := templatesFS.ReadFile(path + ".tmpl")
		if err != nil {
			return err
		}
		if err := collectResourceDeclarations(path, adapter, artifact.name, declarations); err != nil {
			return err
		}
		info, err := os.Lstat(p.workspace.path(path))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return p.workspace.logicalError(err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			skip()
			return nil
		}
		source, err := p.workspace.readFile(path)
		if err != nil {
			return err
		}
		if matchesReleasedResourceFile(source, p.config.GoModuleName, artifact.digest) {
			if err := collectResourceDeclarations(path, source, artifact.name, removed); err != nil {
				return err
			}
			continue
		}
		adapter, err = format.Source(adapter)
		if err != nil {
			return fmt.Errorf("format SQL query adapter %s: %w", path, err)
		}
		if !bytes.Equal(bytes.ReplaceAll(source, []byte("\r\n"), []byte("\n")), adapter) {
			skip()
			return nil
		}
	}
	for name := range declarations {
		delete(removed, name)
	}
	declarations["fingerprint"] = "import"
	preserve, err := p.fingerprintOwnerDepends(removed, declarations)
	if err != nil {
		return err
	}
	if preserve {
		skip()
		return nil
	}
	return p.writeTemplates(templates)
}

// fingerprintOwnerDepends protects package consumers and names outside the recognized helper pair.
func (p *ProjectRenderer) fingerprintOwnerDepends(removed, declarations map[string]string) (bool, error) {
	const directory = "internal/resources/database"
	entries, err := p.workspace.readDir(directory)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !isPackageGoSource(name) || name == "fingerprinting.go" || name == "fingerprinting_test.go" {
			continue
		}
		source, err := p.workspace.readFile(directory, name)
		if err != nil {
			return false, err
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, source, 0)
		if err != nil {
			return true, nil
		}
		if file.Name.Name != "database" {
			continue
		}
		for name := range file.Scope.Objects {
			if declarations[name] != "" {
				return true, nil
			}
		}
		// Unresolved identifiers exclude local bindings and selector names.
		for _, identifier := range file.Unresolved {
			if removed[identifier.Name] != "" {
				return true, nil
			}
		}
		// The parser omits bare literal keys because they may be struct field names.
		retiredKey := false
		ast.Inspect(file, func(node ast.Node) bool {
			literal, ok := node.(*ast.CompositeLit)
			if !ok || retiredKey {
				return !retiredKey
			}
			if _, knownStruct := resourceLiteralType(literal.Type).(*ast.StructType); knownStruct {
				return true
			}
			for _, element := range literal.Elts {
				pair, ok := element.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				identifier, ok := pair.Key.(*ast.Ident)
				if ok && identifier.Obj == nil && removed[identifier.Name] != "" {
					retiredKey = true
					return false
				}
			}
			return true
		})
		if retiredKey {
			return true, nil
		}
	}
	return false, nil
}
