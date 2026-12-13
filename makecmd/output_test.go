package makecmd

import (
	"bytes"
	"strings"
	"testing"

	"goforj.dev/console"
)

// TestQueueOutput checks that regeneration guidance matches the file the maker actually edited.
func TestQueueOutput(t *testing.T) {
	t.Chdir(t.TempDir())
	previous := console.Default()
	t.Cleanup(func() { console.SetDefault(previous) })
	var out bytes.Buffer
	console.SetDefault(console.New(console.Config{Stdout: &out, Color: console.ColorNever, Width: 100}))
	for _, path := range []string{".env", "fixture.env"} {
		writeQueueEnv(t, path, "# Queue\nQUEUE_DRIVER=workerpool\n")
		cmd := QueueCmd{Name: "reports", Workers: 2, EnvFile: path}
		for _, step := range []string{"create", "repeat", "preview", "remove"} {
			out.Reset()
			cmd.Remove = step == "preview" || step == "remove"
			cmd.DryRun = step == "preview"
			if err := cmd.Run(); err != nil {
				t.Fatal(err)
			}
			want := path == ".env" && (step == "create" || step == "remove")
			if strings.Contains(out.String(), "forj generate") != want || strings.Contains(out.String(), "\x1b") {
				t.Errorf("%s %s: %q", path, step, out.String())
			}
			if step == "create" && !strings.Contains(out.String(), "  Configured  Queue reports\n\n  File") {
				t.Errorf("summary %q", out.String())
			}
		}
	}
}
