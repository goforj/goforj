package deploy

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"goforj.dev/internal/testkit"
)

// TestRollbackCommandDurableRecovery exercises retry authorization through the
// host record and command lock, including finalization without another restart.
func TestRollbackCommandDurableRecovery(t *testing.T) {
	for _, route := range []string{"private", "main", "handoff"} {
		for _, snapshot := range []string{"split", "incomplete", "missing", "restarting", "restored", "third release", "unlabeled", "wrong App", "extra App", "no pending", "forward pending", "other pending", "changed manifest", "changed binding", "changed settings", "other daemon", "other project"} {
			t.Run(route+"/"+snapshot, func(t *testing.T) {
				h := fakeHost(t, `"ps -a")
 case "$4" in name=*) exit 0;; esac
 printf '%s' "$SNAPSHOT";;
"ps -q") ;;
"exec forj-ingress")
 case "$4" in
 list) printf '[{"project":"shop-production","domain":"shop.test","upstream":"%s"}]' "$UPSTREAM";;
 status) exit 1;;
 *) exit 2;;
 esac;;
"network inspect") echo '{}';;
`)
				a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
				c, d := strings.Repeat("c", 64), strings.Repeat("d", 64)
				active := h.record.History.Active
				active.Apps = []string{"app", "worker"}
				active.Binding += "  worker:\n    service: worker\n    binary: /app\n"
				for name := range h.record.Artifacts {
					active.Manifest += "  worker:\n    build: ./" + name + "\n    labels:\n      dev.goforj.build: " + b + "\n"
				}
				active.ID = buildSetID(map[string]string{"app": a, "worker": b})
				if route != "private" {
					active.Domain, active.Ingress = "shop.test", "managed"
					active.Manifest = strings.Replace(active.Manifest, "  app:\n", "  app:\n    environment: {API_HTTP_PORT: '3000'}\n", 1)
				}
				previous := active
				previous.Manifest = strings.ReplaceAll(strings.ReplaceAll(active.Manifest, a, c), b, d)
				previous.ID = buildSetID(map[string]string{"app": c, "worker": d})
				h.record.History = deploymentHistory{Active: active, Previous: previous}
				h.record.Pending = &pendingRelease{Release: previous, Environment: h.record.Environment, Rollback: true}
				row := func(service, build, state string) string {
					return fmt.Sprintf("{\"service\":%q,\"build\":%q,\"state\":%q,\"status\":\"Up (healthy)\"}\n", service, build, state)
				}
				services := row("app", c, "running") + row("worker", b, "running")
				allowed := snapshot == "split" || snapshot == "incomplete" || snapshot == "missing" || snapshot == "restarting" || snapshot == "restored"
				switch snapshot {
				case "incomplete":
					services = row("app", c, "running")
				case "missing":
					services = ""
				case "restarting":
					services = row("app", c, "restarting") + row("worker", d, "running")
				case "restored":
					services = row("app", c, "running") + row("worker", d, "running")
				case "third release":
					services = row("app", c, "running") + row("worker", strings.Repeat("e", 64), "running")
				case "unlabeled":
					services += row("app", "", "running")
				case "wrong App":
					services = row("app", c, "running") + row("worker", a, "running")
				case "extra App":
					services += row("cron", a, "running")
				case "no pending":
					h.record.Pending = nil
				case "forward pending":
					h.record.Pending.Rollback = false
				case "other pending":
					h.record.Pending.Release.ID = strings.Repeat("e", 64)
				case "changed manifest":
					h.record.Pending.Release.Manifest += "\n# unrelated operation\n"
				case "changed binding":
					h.record.Pending.Release.Binding += "\n# unrelated operation\n"
				case "changed settings":
					h.record.Pending.Environment = []byte("APP_KEY=changed\n")
				case "other daemon":
					h.record.Pending.Release.Daemon = "other"
				case "other project":
					h.record.Pending.Release.Project = "other"
				}
				allowed = allowed && route != "handoff"
				upstream := "shop-production-web:3000"
				if route == "handoff" {
					upstream = "shop-production-handoff:3000"
				}
				t.Setenv("SNAPSHOT", services)
				t.Setenv("UPSTREAM", upstream)
				writeFakeHost(t, h)
				ownershipMismatch := snapshot == "other daemon" || snapshot == "other project"
				var statusErr error
				raw := testkit.CaptureStdout(t, func() {
					statusErr = (&StatusCmd{Target: h.name, JSON: true}).Run(t.Context())
				})
				if ownershipMismatch {
					if statusErr == nil {
						t.Fatal("status accepted foreign pending release")
					}
				} else {
					var status deploymentStatus
					if err := json.Unmarshal([]byte(raw), &status); err != nil || statusErr != nil || status.RollbackAvailable != allowed {
						t.Fatalf("recovery availability=%t: %s, %v, %v", allowed, raw, statusErr, err)
					}
					output := testkit.CaptureStdout(t, func() {
						if err := (&StatusCmd{Target: h.name}).Run(t.Context()); err != nil {
							t.Fatal(err)
						}
					})
					if strings.Contains(output, "(finish the interrupted rollback)") != allowed {
						t.Fatalf("incorrect recovery advice: %s", output)
					}
				}
				finalize := snapshot == "restored" && allowed
				if !finalize {
					t.Setenv("FORJ_FAKE_SAVE_FAIL", "1")
				}
				err := (&RollbackCmd{Target: h.name, NoInteraction: true}).Run(t.Context())
				if (err == nil) != finalize {
					t.Fatalf("finalize=%t: %v", finalize, err)
				}
				if finalize {
					_, saved, err := openDeployment(t.Context(), h.name)
					if err != nil || saved.record.Pending != nil || saved.record.History.Active.ID != previous.ID {
						t.Fatalf("did not record the restored release: %v", err)
					}
				}
				log, readErr := os.ReadFile("docker.log")
				if readErr != nil || strings.Contains(string(log), "start --attach") != allowed || strings.Contains(string(log), "compose ") {
					t.Fatalf("stage reached=%t, error=%v, log=%s, read=%v", allowed, err, log, readErr)
				}
			})
		}
	}
}

// TestRollbackRepairsRestoredPort covers a healthy restored App left behind its successor's route.
func TestRollbackRepairsRestoredPort(t *testing.T) {
	for _, mode := range []string{"stale", "already fixed", "handoff", "moved domain", "changed port", "lost registry", "publish failed"} {
		t.Run(mode, func(t *testing.T) {
			h := fakeHost(t, `"exec forj-ingress")
 case "$4" in
 list)
  domain=shop.test
  upstream=shop-production-web:3000
  if [ -f verified ]; then
   case "$MODE" in
    "already fixed") upstream=shop-production-web:4000;;
    handoff) upstream=shop-production-handoff:4000;;
    "moved domain") domain=other.test;;
    "changed port") upstream=shop-production-web:5000;;
    "lost registry") exit 1;;
   esac
  fi
  : >verified
  printf '[{"project":"shop-production","domain":"%s","upstream":"%s"}]' "$domain" "$upstream";;
 register)
  test "$*" = "exec forj-ingress ingress register --project shop-production --domain shop.test --upstream shop-production-web:4000"
  test "$MODE" != "publish failed";;
 *) exit 2;;
 esac;;
`)
			t.Setenv("MODE", mode)
			previous := h.record.History.Active
			previous.Domain, previous.Ingress = "shop.test", "managed"
			previous.Manifest += "    environment: {API_HTTP_PORT: '4000'}\n"
			active := previous
			build := strings.Repeat("b", 64)
			active.Manifest = strings.ReplaceAll(strings.ReplaceAll(previous.Manifest, strings.Repeat("a", 64), build), "4000", "3000")
			active.ID = buildSetID(map[string]string{"app": build})
			h.record.History = deploymentHistory{Active: active, Previous: previous}
			h.record.Pending = &pendingRelease{Release: previous, Environment: h.record.Environment, Rollback: true}
			writeFakeHost(t, h)
			err := (&RollbackCmd{Target: h.name, NoInteraction: true}).Run(t.Context())
			success := mode == "stale" || mode == "already fixed"
			if (err == nil) != success || err != nil && !strings.Contains(err.Error(), "retry forj deploy:rollback --target production") {
				t.Fatalf("unexpected rollback result: %v", err)
			}
			_, saved, err := openDeployment(t.Context(), h.name)
			if err != nil || (saved.record.Pending == nil) != success || (saved.record.History.Active.ID == previous.ID) != success {
				t.Fatalf("incorrect release after route repair: %v", err)
			}
			log, err := os.ReadFile("docker.log")
			publish := mode == "stale" || mode == "publish failed"
			if err != nil || strings.Contains(string(log), "ingress register") != publish || strings.Contains(string(log), "compose ") {
				t.Fatalf("unexpected mutation: %s, %v", log, err)
			}
		})
	}
}
