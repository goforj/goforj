package forj

import (
	"fmt"
	"os"
	"path/filepath"
)

// renderLighthouseUI keeps existing bundles active until their owner removes them.
func (p *ProjectRenderer) renderLighthouseUI() error {
	bundle := "internal/lighthouse/ui/dist"
	source := "internal/lighthouse/ui.go.tmpl"
	info, err := os.Lstat(p.workspace.path(bundle))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if info != nil {
		if !info.IsDir() {
			return fmt.Errorf("local Lighthouse bundle must be a directory: %s", bundle)
		}
		index, err := os.Lstat(p.workspace.path(filepath.Join(bundle, "index.html")))
		if err != nil || !index.Mode().IsRegular() {
			return fmt.Errorf("local Lighthouse bundle needs a regular index.html; repair or archive %s before rendering", bundle)
		}
		assets, err := os.Lstat(p.workspace.path(filepath.Join(bundle, "assets")))
		if err != nil || !assets.IsDir() {
			return fmt.Errorf("local Lighthouse bundle needs an assets directory; repair or archive %s before rendering", bundle)
		}
		entries, err := os.ReadDir(p.workspace.path(filepath.Join(bundle, "assets")))
		if err != nil || len(entries) == 0 {
			return fmt.Errorf("local Lighthouse assets directory must not be empty; repair or archive %s before rendering", bundle)
		}
		source = "internal/lighthouse/ui_local.go.tmpl"
	}
	return p.writeTemplateMappings([]templateMapping{mapTemplateTo(source, "internal/lighthouse/ui.go")})
}
