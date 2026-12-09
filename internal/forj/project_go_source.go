package forj

import "strings"

// isPackageGoSource excludes filenames Go always ignores, independently of build tags.
func isPackageGoSource(name string) bool {
	return strings.HasSuffix(name, ".go") && !strings.HasPrefix(name, ".") && !strings.HasPrefix(name, "_")
}
