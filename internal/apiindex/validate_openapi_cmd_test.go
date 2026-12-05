package apiindex

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/goforj/goforj/project"
)

// TestValidateOpenAPICmdReadsSelectedArtifact verifies App scoping and read-only validation.
func TestValidateOpenAPICmdReadsSelectedArtifact(t *testing.T) {
	t.Chdir(t.TempDir())
	const valid = `{
		"openapi": "3.0.3",
		"info": {"title": "Test API", "version": "1"},
		"paths": {
			"/users/{id}": {
				"parameters": [{"name": "id", "in": "path", "required": true, "schema": {"type": "string"}}],
				"get": {"responses": {"200": {"description": "OK", "content": {
					"application/json": {"schema": {"$ref": "#/components/schemas/User"}}
				}}}}
			}
		},
		"components": {"schemas": {"User": {"type": "object"}}}
	}`
	for _, test := range []struct {
		name string
		app  project.App
		path string
		spec string
	}{
		{name: "default", app: project.DefaultApp(), path: "build/openapi.json", spec: valid},
		{
			name: "named",
			app:  project.App{Name: "admin"},
			path: filepath.Join("build", "admin", "openapi.json"),
			spec: `{"openapi":"3.0.3","info":{"title":"Test API","version":"1"},"paths":{}}`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := os.MkdirAll(filepath.Dir(test.path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(test.path, []byte(test.spec), 0o644); err != nil {
				t.Fatal(err)
			}
			var output bytes.Buffer
			cmd := NewValidateOpenAPICmd(func() project.App { return test.app })
			cmd.stdout = &output
			if err := cmd.Run(); err != nil {
				t.Fatal(err)
			}
			if text := output.String(); !strings.Contains(text, "is valid") || !strings.Contains(text, test.path) {
				t.Fatalf("output = %q, want validation success for %s", text, test.path)
			}
			data, err := os.ReadFile(test.path)
			if err != nil || string(data) != test.spec {
				t.Fatalf("artifact contents = %q, error = %v", data, err)
			}
		})
	}
}

// TestValidateOpenAPICmdReportsMissingAndInvalidArtifacts covers the errors a CI step must propagate.
func TestValidateOpenAPICmdReportsMissingAndInvalidArtifacts(t *testing.T) {
	t.Chdir(t.TempDir())
	artifact := filepath.Join("build", "admin", "openapi.json")
	if err := os.MkdirAll(filepath.Dir(artifact), 0o755); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	cmd := NewValidateOpenAPICmd(func() project.App { return project.App{Name: "admin"} })
	cmd.stdout = &output
	err := cmd.Run()
	if !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), `App "admin"`) || !strings.Contains(err.Error(), artifact) {
		t.Fatalf("missing artifact error = %v, want App and path %s", err, artifact)
	}

	for _, test := range []struct {
		name string
		data string
		want string
	}{
		{name: "malformed JSON", data: "{", want: "decode OpenAPI JSON"},
		{name: "missing version", data: `{"info":{"title":"API","version":"1"},"paths":{}}`, want: "OpenAPI version"},
		{name: "invalid version", data: `{"openapi":"invalid","info":{"title":"API","version":"1"},"paths":{}}`, want: "OpenAPI version"},
		{name: "version shorthand", data: `{"openapi":"3.0","info":{"title":"API","version":"1"},"paths":{}}`, want: "OpenAPI version"},
		{name: "unsupported version", data: `{"openapi":"3.99.0","info":{"title":"API","version":"1"},"paths":{}}`, want: "OpenAPI version"},
		{name: "null path item", data: `{"openapi":"3.0.3","info":{"title":"API","version":"1"},"paths":{"/users":null}}`, want: `path "/users" must be an object`},
		{name: "invalid contract", data: `{"openapi":"3.0.3","paths":{}}`, want: "info"},
		{name: "unresolved reference", data: `{"openapi":"3.0.3","info":{"title":"API","version":"1"},"paths":{},"components":{"schemas":{"User":{"$ref":"#/components/schemas/Missing"}}}}`, want: "Missing"},
		{name: "external reference", data: `{"openapi":"3.0.3","info":{"title":"API","version":"1"},"paths":{},"components":{"schemas":{"User":{"$ref":"other.json"}}}}`, want: "external"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := os.WriteFile(artifact, []byte(test.data), 0o644); err != nil {
				t.Fatal(err)
			}
			err := cmd.Run()
			if err == nil || !strings.Contains(err.Error(), test.want) || !strings.Contains(err.Error(), strconv.Quote(artifact)) {
				t.Fatalf("validation error = %v, want %q and artifact path", err, test.want)
			}
		})
	}
	if err := os.Remove(artifact); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(artifact, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Run(); err == nil || !strings.Contains(err.Error(), "read OpenAPI document") {
		t.Fatalf("artifact read error = %v, want read failure", err)
	}
	if output.Len() != 0 {
		t.Fatalf("unexpected success output %q", output.String())
	}
}
