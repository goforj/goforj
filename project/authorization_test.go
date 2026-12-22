package project

import "testing"

// TestAuthorizationComponents keeps identity optional and preserves legacy defaults.
func TestAuthorizationComponents(t *testing.T) {
	base := Components{CLI: true, WebAPI: true, DatabaseSQLite: true, Auth: true}.WithResolvedDependencies()
	if base.Authorization || base.RBAC {
		t.Fatal("unexpected authorization during upgrade")
	}
	if err := (Components{CLI: true, Authorization: true}).ValidateRenderContract(); err != nil {
		t.Fatal(err)
	}
	if err := (Components{CLI: true, RBAC: true}).ValidateRenderContract(); err == nil {
		t.Fatal("persistent roles without a database")
	}
	worker := Components{CLI: true, DatabaseSQLite: true, RBAC: true}.WithResolvedDependencies()
	if !worker.Authorization || worker.Auth {
		t.Fatal(worker)
	}
}
