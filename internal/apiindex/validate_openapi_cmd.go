package apiindex

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"goforj.dev/command"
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

// Define exposes validation alongside the commands that generate API artifacts.
func (c *ValidateOpenAPICmd) Define(cmd *command.Command) {
	cmd.Name("openapi:validate")
	cmd.Summary("Validate the generated OpenAPI document")
	cmd.Group("build")
}

// Run validates the published artifact without modifying the App or its build outputs.
func (c *ValidateOpenAPICmd) Run() error {
	paths := defaultPaths(c.resolveApp())
	data, err := os.ReadFile(paths.openAPI)
	if err != nil {
		return fmt.Errorf("read OpenAPI document for App %q: %w", paths.appName, err)
	}
	if err := validateOpenAPIDocument(data); err != nil {
		return fmt.Errorf("validate OpenAPI document %q for App %q: %w", paths.openAPI, paths.appName, err)
	}
	_, err = fmt.Fprintf(c.stdout, "OpenAPI document for App %q is valid (%s)\n", paths.appName, paths.openAPI)
	return err
}

// validateOpenAPIDocument checks the generated JSON independently with local references only.
func validateOpenAPIDocument(data []byte) error {
	var raw struct {
		Paths map[string]nullOpenAPIPathItem `json:"paths"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("decode OpenAPI JSON: %w", err)
	}
	loader := openapi3.NewLoader()
	document, err := loader.LoadFromData(data)
	if err != nil {
		return err
	}
	// kin-openapi also accepts shorthand versions and normalizes null path items.
	if document.OpenAPIMajorMinor() == "" || strings.Count(document.OpenAPI, ".") != 2 {
		return fmt.Errorf("invalid or unsupported OpenAPI version %q", document.OpenAPI)
	}
	for _, path := range document.Paths.Keys() {
		if raw.Paths[path] {
			return fmt.Errorf("path %q must be an object", path)
		}
	}
	return document.Validate(loader.Context)
}

// nullOpenAPIPathItem records null without retaining a copy of each path's operations.
type nullOpenAPIPathItem bool

// UnmarshalJSON records null before the OpenAPI loader normalizes path items.
func (item *nullOpenAPIPathItem) UnmarshalJSON(data []byte) error {
	*item = nullOpenAPIPathItem(string(data) == "null")
	return nil
}
