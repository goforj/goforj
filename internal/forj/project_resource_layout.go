package forj

import (
	"fmt"
	"path"
	"strings"

	"github.com/goforj/goforj/internal/generate"

	"github.com/goforj/goforj/project"
)

// resourceTemplateDestination keeps one source for each artifact even while Projects use both layouts.
func resourceTemplateDestination(layout project.ResourceLayout, source string) string {
	output := strings.TrimSuffix(source, ".tmpl")
	if relative, ok := strings.CutPrefix(output, "internal/resources/"); ok {
		family, name, _ := strings.Cut(relative, "/")
		return layout.PackagePath(family) + "/" + name
	}
	if output == "internal/auth/mail_delivery.go" && !layout.Namespaced() {
		return layout.PackagePath("mail") + "/auth_delivery.go"
	}
	return output
}

// isResourcePackageImport recognizes both layouts when checking existing source dependencies.
func isResourcePackageImport(importPath, family string) bool {
	return strings.HasSuffix(importPath, "/"+project.FlatResourceLayout.PackagePath(family)) ||
		strings.HasSuffix(importPath, "/"+project.NamespacedResourceLayout.PackagePath(family))
}

// validateNamespacedResourceResidue blocks disabled resources that still have framework-owned files.
func (p *ProjectRenderer) validateNamespacedResourceResidue(components project.Components) error {
	if !p.config.ResourceLayout.Namespaced() {
		return nil
	}
	inactive := make(map[string]string)
	for _, family := range project.ResourceCatalog() {
		// Other families already have component transition checks.
		if (family.Key == project.ResourceMail || family.Key == project.ResourceDatabase) && !family.AppliesTo(components) {
			inactive[p.config.ResourceLayout.PackagePath(family.PackageName)] = family.Label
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
