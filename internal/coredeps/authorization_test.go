package coredeps

import (
	"slices"
	"testing"

	"goforj.dev/project"
	"goforj.dev/version"
)

// TestAuthorizationModules keeps non-participating Projects unchanged and makes each opt-in buildable.
func TestAuthorizationModules(t *testing.T) {
	before, dirty := version.Version, version.Dirty
	t.Cleanup(func() { version.Version, version.Dirty = before, dirty })
	version.Version, version.Dirty = "dev", true
	const root = "github.com/goforj/authz"
	const adapter = root + "/rbac/ormrbac"
	for _, tc := range []struct {
		components             project.Components
		framework              string
		standalone, persistent bool
	}{
		{project.Components{CLI: true, Auth: true, DatabaseSQLite: true}, FrameworkModuleMinimum, false, false},
		{project.Components{Authorization: true}, authorizationFrameworkMinimum, true, false},
		{project.Components{RBAC: true, DatabaseSQLite: true}, authorizationFrameworkMinimum, true, true},
		{project.Components{RBAC: true, DatabaseSQLite: true, Cache: true}, authorizationFrameworkMinimum, true, true},
	} {
		modules := SyncCoreLibraries(tc.components)
		cache := "goforj.dev/cache@" + MustVersionFor("goforj.dev/cache")
		if slices.Contains(modules, cache) != tc.persistent || !slices.Contains(modules, "goforj.dev@"+tc.framework) ||
			slices.Contains(modules, root+"@"+MustVersionFor(root)) != tc.standalone ||
			slices.Contains(modules, adapter+"@"+MustVersionFor(adapter)) != tc.persistent {
			t.Errorf("unexpected dependencies for %+v: %v", tc.components, modules)
		}
	}
	version.Version, version.Dirty = "v1.0.0", false
	if !slices.Contains(SyncCoreLibraries(project.Components{Authorization: true}), "goforj.dev@v1.0.0") || !UsesMinimumVersion(root) || !UsesMinimumVersion(adapter) {
		t.Error("newer consumer versions should be preserved")
	}
}
