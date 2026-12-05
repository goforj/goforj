package testkit

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/goforj/goforj/internal/projectlayout"
	"github.com/goforj/goforj/project"
)

// WriteAppLauncher creates a stock launcher for tests that discover or remove an App by its entrypoint.
func WriteAppLauncher(t *testing.T, path string) {
	t.Helper()
	commandDir := filepath.Dir(path)
	root := filepath.Dir(filepath.Dir(commandDir))
	module := "example.com/testapp"
	config, err := project.LoadProjectConfigAt(root)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if config != nil && config.GoModuleName != "" {
		module = config.GoModuleName
	}
	source, err := projectlayout.RenderAppLauncher(module, project.AppForName(filepath.Base(commandDir)), false)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(commandDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, source, 0o644); err != nil {
		t.Fatal(err)
	}
}
