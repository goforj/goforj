//go:build integration

package forj

import (
	"path/filepath"
	"strings"
	"testing"

	"goforj.dev/internal/testkit"
)

// TestScheduleMakerFromGeneratedModule exercises the maker selected by a fresh
// Project. Replacing goforj.dev with the checkout would mask an outdated pin.
func TestScheduleMakerFromGeneratedModule(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "desk")
	forj := testkit.EnsureIntegrationForjBinary(t)
	env := testkit.ProcessGoEnv(testkit.EnsureIntegrationToolsDir(t), nil)
	requireAppTestkitCommand(t, root, env, forj, "new", "--no-interaction",
		"--name=Desk", "--module=example.com/desk", "--path="+dir,
		"--components=cli,scheduler", "--atlas=skip")

	module, err := runAppTestkitCommand(t, dir, env, "go", "list", "-m", "-f",
		"{{if not .Replace}}{{.Version}}{{end}}", "goforj.dev")
	if err != nil || strings.TrimSpace(module) == "" {
		t.Fatalf("expected a versioned goforj.dev without replacements, got %q: %v", module, err)
	}
	t.Logf("generated Project selected goforj.dev@%s", strings.TrimSpace(module))
	requireAppTestkitCommand(t, dir, env, forj, "make:schedule", "tickets:check", "--every", "5m")
	assertFileContains(t, filepath.Join(dir, "internal/tickets/check_schedule.go"), []string{
		"Define(def *schedule.Definition)",
		`def.Name("tickets:check").EveryFiveMinutes()`,
	})
	assertFileContains(t, filepath.Join(dir, "app/wire/inject_schedules_app.go"), []string{
		"schedules.Defined(checkSchedule)",
	})
	requireAppTestkitCommand(t, dir, env, forj, "build", "-o", "./bin/app")
}
