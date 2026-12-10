package build

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// writeOpenAPIOverlay supplies go:embed with this invocation's document without modifying shared App sources.
func writeOpenAPIOverlay(dir, root string, document []byte) (string, error) {
	spec := filepath.Join(dir, "openapi.json")
	if err := os.WriteFile(spec, document, 0o600); err != nil {
		return "", err
	}
	overlay := struct{ Replace map[string]string }{
		Replace: map[string]string{filepath.Join(root, "internal", "http", "openapi.embed"): spec},
	}
	config, err := json.Marshal(overlay)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "overlay.json")
	return path, os.WriteFile(path, config, 0o600)
}
