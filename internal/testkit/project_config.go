package testkit

import (
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/goforj/goforj/project"
	"github.com/goforj/goforj/version"
	"gopkg.in/yaml.v3"
)

// WriteProjectConfig writes a test project config while preserving raw component selections.
func WriteProjectConfig(path string, config project.Config) error {
	return writeProjectConfig(path, config, true)
}

// writeProjectConfig distinguishes checkout fixtures from published-module consumers.
func writeProjectConfig(path string, config project.Config, useCheckout bool) error {
	config.Render.StarterKit = project.NormalizeStarterKit(config.Render.StarterKit)
	if strings.TrimSpace(config.Render.GoForjVersion) == "" {
		config.Render.GoForjVersion = version.Semver()
	}
	// Maintainer fixtures exercise packages in the same checkout as their renderer.
	// Installed tools can still run these fixtures against their published module.
	const frameworkModule = "github.com/goforj/goforj"
	if _, configured := config.Render.ModuleReplaces[frameworkModule]; useCheckout && !configured {
		if root, ok := checkoutForRenderFixture(); ok {
			replacements := map[string]string{frameworkModule: root}
			maps.Copy(replacements, config.Render.ModuleReplaces)
			config.Render.ModuleReplaces = replacements
		}
	}
	data, err := yaml.Marshal(&config)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// checkoutForRenderFixture limits local replacements to development checkouts, including linked worktrees.
func checkoutForRenderFixture() (string, bool) {
	root, err := RepoRoot()
	if err != nil {
		return "", false
	}
	_, err = os.Stat(filepath.Join(root, ".git"))
	return root, err == nil
}
