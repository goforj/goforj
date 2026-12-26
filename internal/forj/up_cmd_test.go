package forj

import (
	"goforj.dev/internal/commandtest"
	"os"
	"testing"
)

// TestUpCmd keeps foreground setup and migration tasks out of the detached startup path.
func TestUpCmd(t *testing.T) {
	t.Chdir(t.TempDir())
	root := RootCmd{}
	if _, err := commandtest.Parse(t.Context(), []string{"up"}, root.CommandList()...); err != nil {
		t.Fatal(err)
	}
	if err := root.UpCmd.Run(); err == nil {
		t.Fatal("missing Project accepted")
	}
	for _, tc := range []struct {
		command string
		fail    bool
	}{{"", false}, {"touch started", false}, {"exit 33", true}} {
		config := "project_name: Example\nmodule_name: example.com/app\ndev:\n  pre:\n    - name: Unrelated setup\n      cmd: exit 42\n"
		if tc.command != "" {
			config += "    - name: Run Docker Compose\n      cmd: " + tc.command + "\n"
		}
		if err := os.WriteFile(".goforj.yml", []byte(config), 0600); err != nil {
			t.Fatal(err)
		}
		if err := root.UpCmd.Run(); (err != nil) != tc.fail {
			t.Fatalf("command %q: %v", tc.command, err)
		}
		if tc.command == "touch started" {
			if _, err := os.Stat("started"); err != nil {
				t.Fatal(err)
			}
		}
	}
}
