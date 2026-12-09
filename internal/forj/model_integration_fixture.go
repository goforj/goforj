package forj

import (
	"bytes"
	"embed"
	"os"
	"path/filepath"
	"text/template"

	"github.com/goforj/goforj/project"
)

// modelIntegrationFixtures exercise the App's actual database provider only inside temporary integration Projects.
//
//go:embed testdata/modelgen/*.go.tmpl
var modelIntegrationFixtures embed.FS

// writeModelIntegrationFixture gives the selected database suite access to the rendered App's internal packages.
func writeModelIntegrationFixture(root, driver string) error {
	config, err := project.LoadProjectConfigAt(root)
	if err != nil {
		return err
	}
	name := "make_model_" + driver + "_integration_test.go"
	t, err := template.ParseFS(modelIntegrationFixtures, "testdata/modelgen/"+name+".tmpl")
	if err != nil {
		return err
	}
	var source bytes.Buffer
	if err := t.Execute(&source, struct {
		GoModuleName string
		Components   project.Components
	}{config.GoModuleName, project.ProjectComponents(config)}); err != nil {
		return err
	}
	dir := filepath.Join(root, "internal", "modelgentest")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, name), source.Bytes(), 0644)
}
