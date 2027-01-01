package forj

import (
	"testing"

	"goforj.dev/internal/commandtest"
)

// TestHostProvisionCommand ensures a destination is required even outside a Project.
func TestHostProvisionCommand(t *testing.T) {
	root := RootCmd{}
	if _, err := commandtest.Parse(t.Context(), []string{"host:provision"}, root.CommandList()...); err == nil {
		t.Fatal("accepted a missing SSH destination")
	}
	args := []string{"host:provision", "deploy@host:2222", "--dry-run", "--grant-docker-access"}
	name, err := commandtest.Parse(t.Context(), args, root.CommandList()...)
	got := root.HostProvisionCmd
	if err != nil || name != "host:provision" || got.Host != args[1] || !got.DryRun || !got.GrantDockerAccess {
		t.Fatalf("command %q: %#v, error %v", name, got, err)
	}
}
