package forj

import (
	"strings"

	"goforj.dev/project"
)

// isResourcePackageImport checks source dependencies on the generated resource package.
func isResourcePackageImport(importPath, family string) bool {
	return strings.HasSuffix(importPath, "/"+project.ResourcePackagePath(family))
}
