package http

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"goforj.dev/env/v3"
	"goforj.dev/openapiui"
	"goforj.dev/web"
)

// EmbeddedOpenAPI holds the document supplied by the selected App's entrypoint.
var EmbeddedOpenAPI []byte

// defaultOpenAPISpecPath keeps the default App artifact compatible with existing GoForj projects.
const defaultOpenAPISpecPath = "build/openapi.json"

// openapiRoutes keeps API documentation opt-out while honoring the legacy environment variable during migration.
func (s *Server) openapiRoutes() []web.RouteGroup {
	if s.localApp != "" {
		return nil
	}
	// Older projects enable docs for an empty flag and disable them for a malformed one.
	swagger := os.Getenv("SWAGGER_ENABLED") == "" || env.Get("SWAGGER_ENABLED", false)
	legacyDefault := env.Get("API_SWAGGER_ENABLED", swagger)
	if !env.Get("API_OPENAPI_ENABLED", legacyDefault) {
		return nil
	}

	return openapiui.Routes(s.openapiSpecHandler)
}

// openapiSpecHandler serves only the active App artifact and explains how to create it when absent.
func (s *Server) openapiSpecHandler(r web.Context) error {
	specPath := os.Getenv("OPENAPI_SPEC_PATH")
	if specPath == "" {
		if len(EmbeddedOpenAPI) > 0 {
			return r.Blob(http.StatusOK, "application/json", EmbeddedOpenAPI)
		}
		specPath = defaultOpenAPISpecPathForApp()
	}
	info, err := os.Stat(specPath)
	if errors.Is(err, os.ErrNotExist) {
		return r.JSON(http.StatusNotFound, map[string]string{
			"error": "OpenAPI document is missing",
			"app":   activeOpenAPIAppName(),
			"path":  specPath,
			"hint":  fmt.Sprintf(`Run %q before opening the API reference.`, apiIndexBuildCommandForApp()),
		})
	}
	if err != nil {
		return fmt.Errorf("inspect OpenAPI document %q: %w", specPath, err)
	}
	if info.IsDir() {
		return r.JSON(http.StatusInternalServerError, map[string]string{
			"error": "OpenAPI document path is a directory",
			"app":   activeOpenAPIAppName(),
			"path":  specPath,
		})
	}
	return r.File(specPath)
}

// defaultOpenAPISpecPathForApp maps the process App identity to the artifact layout used by the build pipeline.
func defaultOpenAPISpecPathForApp() string {
	app := activeOpenAPIAppName()
	if app == "" || app == "app" {
		return defaultOpenAPISpecPath
	}
	return filepath.Join("build", app, "openapi.json")
}

// activeOpenAPIAppName normalizes an unset process identity to the conventional default App name.
func activeOpenAPIAppName() string {
	app := strings.TrimSpace(os.Getenv("FORJ_APP"))
	if !isSafeOpenAPIAppName(app) {
		return "app"
	}
	return app
}

// isSafeOpenAPIAppName keeps implicit App selection inside the generated build directory; OPENAPI_SPEC_PATH remains the explicit path override.
func isSafeOpenAPIAppName(name string) bool {
	if name == "" || name == "." || name == ".." || strings.HasPrefix(name, "-") || strings.HasSuffix(name, "-") {
		return false
	}
	previousWasSeparator := false
	for index, character := range name {
		if character >= 'a' && character <= 'z' {
			previousWasSeparator = false
			continue
		}
		if index > 0 && character >= '0' && character <= '9' {
			previousWasSeparator = false
			continue
		}
		if character == '-' && !previousWasSeparator {
			previousWasSeparator = true
			continue
		}
		return false
	}
	return true
}

// apiIndexBuildCommandForApp gives additional apps a command users can run directly from the project root.
func apiIndexBuildCommandForApp() string {
	app := activeOpenAPIAppName()
	if app == "app" {
		return "forj build:api-index"
	}
	return "forj " + app + " build:api-index"
}
