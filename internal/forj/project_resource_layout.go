package forj

import (
	"strings"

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
