package forj

import (
	"path/filepath"
	"testing"
)

// TestCacheOwnerSearchIgnoresCompilerExcludedGoFiles keeps inert leftovers from blocking full renders.
func TestCacheOwnerSearchIgnoresCompilerExcludedGoFiles(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{".leftover.go", "_leftover.go"} {
		writeProjectRendererTestFile(t, filepath.Join(root, name), "not valid Go source\n")
	}
	writeProjectRendererTestFile(t, filepath.Join(root, "owner.go"), "package owner\n")
	workspace, err := resolveProjectRenderWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	search := &cacheOwnerDependencySearch{workspace: workspace, packageStates: map[string]bool{}}
	dependency, err := search.scanPackage(".", func(string) bool { return false })
	if err != nil || dependency != "" {
		t.Fatalf("ignored files changed owner search: dependency=%q, error=%v", dependency, err)
	}
}
