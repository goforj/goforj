package forj

import (
	"fmt"
	"os"
	"path/filepath"
)

// renderLighthouseUI keeps existing bundles active until their owner removes them.
func (p *ProjectRenderer) renderLighthouseUI() error {
	local, err := p.workspace.hasLocalLighthouseBundle()
	if err != nil {
		return err
	}
	dest := "internal/lighthouse/ui.go"
	if local {
		return p.renderTemplateFile(dest, "internal/lighthouse/ui_local.go.tmpl", p.config)
	}
	// Fresh Projects call lighthouseui.Mount directly. Older Projects can have
	// App-owned code that still calls the former readAsset helper.
	exists, err := p.workspace.exists(dest)
	if err != nil || !exists {
		return err
	}
	return p.renderTemplateFile(dest, "internal/lighthouse/ui.go.tmpl", p.config)
}

// hasLocalLighthouseBundle verifies an existing bundle before switching its routes or embed.
func (w projectRenderWorkspace) hasLocalLighthouseBundle() (bool, error) {
	bundle := "internal/lighthouse/ui/dist"
	info, err := os.Lstat(w.path(bundle))
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	if info != nil {
		if !info.IsDir() {
			return false, fmt.Errorf("local Lighthouse bundle must be a directory: %s", bundle)
		}
		index, err := os.Lstat(w.path(filepath.Join(bundle, "index.html")))
		if err != nil || !index.Mode().IsRegular() {
			return false, fmt.Errorf("local Lighthouse bundle needs a regular index.html; repair or archive %s before rendering", bundle)
		}
		assets, err := os.Lstat(w.path(filepath.Join(bundle, "assets")))
		if err != nil || !assets.IsDir() {
			return false, fmt.Errorf("local Lighthouse bundle needs an assets directory; repair or archive %s before rendering", bundle)
		}
		entries, err := os.ReadDir(w.path(filepath.Join(bundle, "assets")))
		if err != nil || len(entries) == 0 {
			return false, fmt.Errorf("local Lighthouse assets directory must not be empty; repair or archive %s before rendering", bundle)
		}
		return true, nil
	}
	return false, nil
}
