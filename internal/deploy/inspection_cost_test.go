package deploy

import (
	"io"
	"os"
	"strings"
	"testing"

	"goforj.dev/internal/compose"
	"goforj.dev/internal/deploy/targets"
)

// TestSelectedInspectionBudget protects the number of Docker round trips on
// an SSH host. Count invocations because the state helper embeds a shell script.
func TestSelectedInspectionBudget(t *testing.T) {
	for _, command := range []string{"ps", "logs -f app", "logs --tail all"} {
		t.Run(command, func(t *testing.T) {
			h := fakeHost(t, "")
			if err := targets.Select(targets.Selection{Name: h.name, Project: h.project, Context: h.shared.Context, Daemon: h.engine.id}); err != nil {
				t.Fatal(err)
			}
			cmd, handled, err := Dispatch(strings.Fields(command), io.Discard)
			if err != nil || !handled || cmd == nil {
				t.Fatalf("inspect %s: handled=%t, cmd=%v, err=%v", command, handled, cmd, err)
			}
			if err := cmd.Run(); err != nil {
				t.Fatal(err)
			}
			trace, err := os.ReadFile("docker.log")
			if err != nil {
				t.Fatal(err)
			}
			calls := strings.Split(string(trace), "--context fixture ")[1:]
			if len(calls) != 4 || !strings.HasPrefix(calls[0], "info ") ||
				!strings.HasPrefix(calls[1], "volume ls ") ||
				!strings.HasPrefix(calls[2], "run --rm ") || !strings.Contains(calls[2], "dst=/state,readonly") ||
				!strings.Contains(calls[2], "state.json") || !strings.HasPrefix(calls[3], "compose --project-name "+h.project+" ") {
				t.Fatalf("expected daemon check, volume check, read-only state, then Compose. Got %s", trace)
			}
		})
	}
}

// BenchmarkInspectionCommand measures client-side preparation only. It does
// not launch Docker or include network latency.
func BenchmarkInspectionCommand(b *testing.B) {
	d := composeDeployment{Binding: compose.Binding{Project: "shop-production"}}
	var record hostRecord
	record.History.Active.Manifest = "services:\n  app: {image: shop-web}\n  worker: {image: shop-worker}\n  db: {image: postgres}\n"
	record.Override = []byte("services:\n  app:\n    env_file: [private.env]\n  cache: {image: redis}\n")
	args := []string{"logs", "--tail=100", "app"}
	b.ReportAllocs()
	for b.Loop() {
		cmd, err := d.inspectCommand(b.Context(), args, record)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := io.Copy(io.Discard, cmd.Stdin); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkReleaseInspection includes validation on each command. It measures
// parsing and local preparation, excluding Docker startup and SSH latency.
func BenchmarkReleaseInspection(b *testing.B) {
	for _, operation := range []string{"status", "runtime"} {
		b.Run(operation, func(b *testing.B) {
			saved := fixtureHTTPRecord()
			target := destination{project: saved.Project, name: saved.Target, module: saved.Module}
			b.ReportAllocs()
			for b.Loop() {
				record := saved
				if err := record.validate(target, saved.Daemon); err != nil {
					b.Fatal(err)
				}
				active := record.History.Active
				switch operation {
				case "status":
					var status deploymentStatus
					status.resolveAccess(b.Context(), "", active)
					if status.noHTTP {
						b.Fatal("lost HTTP endpoint")
					}
				case "runtime":
					if _, err := active.composeBinding(""); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}
