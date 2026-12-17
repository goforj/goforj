package cli

import "testing"

// TestProjectCommand keeps global management and upgrade entry points independent of Project pins.
func TestProjectCommand(t *testing.T) {
	for _, args := range [][]string{nil, {"--version"}, {"new"}, {"render", "--plan"}, {"atlas:install", "--global"}, {"atlas:update", "--dry-run"}, {"atlas:doctor"}, {"atlas:mcp", "--router"}, {"atlas:eval", "run"}} {
		if projectCommand(args) {
			t.Errorf("delegated %v", args)
		}
	}
	for _, args := range [][]string{{"build"}, {"atlas:install"}, {"atlas:update"}, {"atlas:mcp"}, {"admin", "make:controller", "posts"}, {"make:model", "notes"}, {"migrate", "--dry-run"}} {
		if !projectCommand(args) {
			t.Errorf("ignored pin for %v", args)
		}
	}
}
