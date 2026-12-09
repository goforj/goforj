package forj

import (
	"bytes"
	"fmt"
	"go/format"
	"os"
)

// renderSQLShapeAdapters replaces pristine SQL scaffolds together so application changes keep their matching tests.
func (p *ProjectRenderer) renderSQLShapeAdapters() error {
	artifacts := []struct{ name, digest string }{
		{"fingerprinting.go", "01fca9c2906cd6ce698059ffc477951fa62a8d3a76f74371acef6cfe7b996526"},
		{"fingerprinting_test.go", "97458c9d034f381b9942b0770317be6e7b6b1e620a38a7f6cd4cbfe122d0e742"},
	}
	var templates []string
	for _, artifact := range artifacts {
		path := "internal/resources/database/" + artifact.name
		templates = append(templates, path+".tmpl")
		source, err := p.workspace.readFile(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if matchesReleasedResourceFile(source, p.config.GoModuleName, artifact.digest) {
			continue
		}
		adapter, err := templatesFS.ReadFile(path + ".tmpl")
		if err != nil {
			return err
		}
		adapter, err = format.Source(adapter)
		if err != nil {
			return fmt.Errorf("format SQL query adapter %s: %w", path, err)
		}
		if !bytes.Equal(bytes.ReplaceAll(source, []byte("\r\n"), []byte("\n")), adapter) {
			for _, artifact := range artifacts {
				p.stats.recordSkipped("internal/resources/database/" + artifact.name)
			}
			return nil
		}
	}
	return p.writeTemplates(templates)
}
