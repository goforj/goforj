package apiindex

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/goforj/goforj/project"
)

// ValidateOpenAPICmd checks an App's generated OpenAPI document as a standalone CI step.
type ValidateOpenAPICmd struct {
	resolveApp AppResolver
	stdout     io.Writer
}

// NewValidateOpenAPICmd keeps artifact selection late-bound to the framework's App dispatch.
func NewValidateOpenAPICmd(resolveApp AppResolver) *ValidateOpenAPICmd {
	return &ValidateOpenAPICmd{resolveApp: resolveApp, stdout: os.Stdout}
}

// Signature exposes validation alongside the commands that generate API artifacts.
func (*ValidateOpenAPICmd) Signature() string {
	return `name:"openapi:validate" help:"Validate the generated OpenAPI document" group:"build"`
}

// Run validates the published artifact without modifying the App or its build outputs.
func (c *ValidateOpenAPICmd) Run() error {
	paths := defaultPaths(c.resolveApp())
	data, err := os.ReadFile(paths.openAPI)
	if errors.Is(err, os.ErrNotExist) {
		command := "forj build:api-index"
		if paths.appName != project.DefaultAppName {
			command = "forj " + paths.appName + " build:api-index"
		}
		return fmt.Errorf("OpenAPI document for App %q is missing at %q. Run %q for a Web API App", paths.appName, paths.openAPI, command)
	}
	if err != nil {
		return fmt.Errorf("read OpenAPI document %q for App %q: %w", paths.openAPI, paths.appName, err)
	}
	if err := validateOpenAPIDocument(data); err != nil {
		return fmt.Errorf("validate OpenAPI document %q for App %q: %w", paths.openAPI, paths.appName, err)
	}
	_, err = fmt.Fprintf(c.stdout, "OpenAPI document for App %q is valid (%s)\n", paths.appName, paths.openAPI)
	return err
}

// validateOpenAPIDocument checks the generated JSON independently with local references only.
func validateOpenAPIDocument(data []byte) error {
	if !json.Valid(data) {
		return errors.New("invalid JSON")
	}
	loader := openapi3.NewLoader()
	document, err := loader.LoadFromData(data)
	if err != nil {
		return err
	}
	return document.Validate(loader.Context)
}
