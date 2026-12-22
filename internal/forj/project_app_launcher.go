package forj

import (
	"fmt"
	"os"
	"path/filepath"

	"goforj.dev/internal/projectlayout"
	"goforj.dev/project"
)

// validateAppLaunchers detects conflicting entry points before scaffold writes.
func (p *ProjectRenderer) validateAppLaunchers(apps []project.App) error {
	root, err := os.OpenRoot(p.workspace.root)
	if err != nil {
		return p.workspace.logicalError(err)
	}
	defer root.Close()

	for _, app := range apps {
		path := projectlayout.Entrypoint(".", app)
		info, err := root.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return p.workspace.logicalError(err)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("App launcher %s must be a regular file", path)
		}
		source, err := root.ReadFile(path)
		if err != nil {
			return p.workspace.logicalError(err)
		}
		if !projectlayout.GeneratedAppLauncher(source, p.config.GoModuleName, app) {
			return fmt.Errorf("App launcher %s contains custom code. Move App customizations into registration or lifecycle files, or rename the standalone command if it shares the App name", path)
		}
	}
	return nil
}

// validateAppComposition protects the destinations that a render can replace in existing Apps.
func (p *ProjectRenderer) validateAppComposition(apps []project.App) error {
	if err := p.validateAppLaunchers(apps); err != nil {
		return err
	}
	root, err := os.OpenRoot(p.workspace.root)
	if err != nil {
		return p.workspace.logicalError(err)
	}
	defer root.Close()
	for _, app := range apps {
		if err := appRenderComponents(p.config, app).ValidateRenderContract(); err != nil {
			return fmt.Errorf("App %s: %w", app.Name, err)
		}
		if _, err := p.appOpenAPIEmbed(app); err != nil {
			return err
		}
		path := filepath.Join(projectlayout.AppDir(".", app), "make_commands.go")
		if err := validateMakerGroupDestination(root, path); err != nil {
			return p.workspace.logicalError(err)
		}
	}
	return nil
}

// validateMakerGroupDestination protects files Projects could own before MakeCommands was generated.
func validateMakerGroupDestination(root *os.Root, path string) error {
	info, err := root.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode().IsRegular() {
		source, err := root.ReadFile(path)
		if err != nil {
			return err
		}
		if projectlayout.GeneratedMakerGroup(source) {
			return nil
		}
	}
	return fmt.Errorf("App maker destination %s is already in use. Move the existing file before rendering", path)
}
