package forj

import (
	"fmt"
	"path"
	"strings"

	"github.com/goforj/goforj/internal/generate"
	"github.com/goforj/goforj/project"
)

// isResourcePackageImport checks source dependencies on the generated resource package.
func isResourcePackageImport(importPath, family string) bool {
	return strings.HasSuffix(importPath, "/"+project.ResourcePackagePath(family))
}

// validateNamespacedResourceResidue blocks disabled resources that still have framework-owned files.
func (p *ProjectRenderer) validateNamespacedResourceResidue(components project.Components) error {
	inactive := make(map[string]string)
	for _, family := range project.ResourceCatalog() {
		// Other families already have component transition checks.
		if (family.Key == project.ResourceMail || family.Key == project.ResourceDatabase) && !family.AppliesTo(components) {
			inactive[project.ResourcePackagePath(family.PackageName)] = family.Label
		}
	}
	if len(inactive) == 0 {
		return nil
	}
	for _, artifact := range generate.ResourceArtifacts() {
		family := inactive[path.Dir(artifact.Namespaced)]
		if family == "" {
			continue
		}
		exists, err := p.workspace.renderPathExists(artifact.Namespaced)
		if err != nil {
			return err
		}
		if exists {
			return fmt.Errorf("cannot disable %s while generated resource artifact %s exists; reconcile the resource files first", family, artifact.Namespaced)
		}
	}
	return nil
}
