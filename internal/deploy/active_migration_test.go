package deploy

import (
	"io"
	"os"
	"strings"
	"testing"

	"goforj.dev/internal/compose"
	"gopkg.in/yaml.v3"
)

// TestHostLockChecksActiveAndPendingMigrations protects detached migrations
// even when a staged release removes or renames the active migration service.
func TestHostLockChecksActiveAndPendingMigrations(t *testing.T) {
	for _, tc := range []struct {
		name, active, pending, service, state, want string
		staged, fail                                bool
		inspections                                 int
	}{
		{name: "no migrations"},
		{name: "staged without migrations", staged: true},
		{name: "active running", active: "migrate_app", service: "migrate_app", state: "running", want: "migration migrate_app is still running", inspections: 1},
		{name: "active restarting", active: "migrate_app", service: "migrate_app", state: "restarting", want: "migration migrate_app is still restarting", inspections: 1},
		{name: "active paused", active: "migrate_app", service: "migrate_app", state: "paused", want: "migration migrate_app is still paused", inspections: 1},
		{name: "pending removed migration", active: "migrate_app", staged: true, service: "migrate_app", state: "running", want: "migration migrate_app", inspections: 1},
		{name: "pending renamed migration", active: "migrate_app", pending: "migrate_next", staged: true, service: "migrate_app", state: "running", want: "migration migrate_app", inspections: 1},
		{name: "pending migration running", active: "migrate_app", pending: "migrate_next", staged: true, service: "migrate_next", state: "running", want: "migration migrate_next", inspections: 1},
		{name: "pending only migration", pending: "migrate_next", staged: true, service: "migrate_next", state: "running", want: "migration migrate_next", inspections: 1},
		{name: "same migration", active: "migrate_app", pending: "migrate_app", staged: true, service: "migrate_app", state: "running", want: "migration migrate_app", inspections: 1},
		{name: "completed migrations", active: "migrate_app", pending: "migrate_next", staged: true, service: "migrate_app", state: "exited", inspections: 1},
		{name: "unrelated running service", active: "migrate_app", service: "unrelated", state: "running", inspections: 1},
		{name: "inspection failure", active: "migrate_app", fail: true, want: "proxy ps", inspections: 1},
		{name: "bad active binding", active: "bad", want: "read active migration services"},
		{name: "bad pending binding", active: "migrate_app", pending: "bad", staged: true, want: "read pending migration services"},
		{name: "empty migration list", active: "empty"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := liveHostFixture(t)
			configure := func(r *deploymentRelease, migration string) {
				r.Migrates = migration != ""
				switch migration {
				case "bad":
					r.Binding = "bad: ["
				case "", "empty":
				default:
					r.Binding += "migrations: [" + migration + "]\n"
				}
			}
			if tc.staged {
				h.record.Pending = &pendingRelease{Release: h.record.History.Active, Environment: h.record.Environment}
				configure(&h.record.Pending.Release, tc.pending)
			}
			configure(&h.record.History.Active, tc.active)
			writeFakeHost(t, h)
			t.Setenv("FORJ_TEST_SERVICES", `{"service":"`+tc.service+`","state":"`+tc.state+`"}`)
			if tc.fail {
				t.Setenv("FORJ_TEST_INSPECT_FAIL", "yes")
			}
			unlock, err := h.lock(compose.WithDockerContext(t.Context(), "fixture"), lockDeploy)
			if tc.want == "" {
				if err != nil || unlock == nil {
					t.Fatalf("migration guard refused safe state: %v", err)
				}
				if err := unlock(); err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) || unlock != nil {
				t.Fatalf("want %q with no lock, got %v", tc.want, err)
			}
			calls, err := os.ReadFile("docker.log")
			if err != nil || strings.Count(string(calls), "ps -a ") != tc.inspections {
				t.Fatalf("want %d migration inspections: %s, %v", tc.inspections, calls, err)
			}
			if _, err := os.Stat("owner"); !os.IsNotExist(err) {
				t.Fatalf("migration check stranded host lock: %v", err)
			}
		})
	}
}

// TestDispatchRefusesActiveMigrationWithoutPending prevents managed lifecycle
// commands from interrupting a migration started by up, start or restart.
func TestDispatchRefusesActiveMigrationWithoutPending(t *testing.T) {
	for _, operation := range []string{"up", "start", "restart", "stop", "down"} {
		t.Run(operation, func(t *testing.T) {
			h := liveHostFixture(t)
			h.record.History.Active.Migrates = true
			h.record.History.Active.Binding += "migrations: [migrate_app]\n"
			h.record.History.Active.Manifest += "  migrate_app:\n    image: shop-production-app\n    command: [migrate]\n"
			writeFakeHost(t, h)
			t.Setenv("FORJ_TEST_SERVICES", `{"service":"migrate_app","state":"running"}`)
			cmd, handled, err := Dispatch([]string{"use", "production", "--no-interaction", operation}, io.Discard)
			if cmd != nil || !handled || err == nil || !strings.Contains(err.Error(), "migration migrate_app is still running") {
				t.Fatalf("Dispatch accepted %s during migration: handled=%t, err=%v", operation, handled, err)
			}
			for _, path := range []string{"owner", "changes"} {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatalf("refused %s left %s: %v", operation, path, err)
				}
			}
			t.Setenv("FORJ_TEST_SERVICES", `{"service":"migrate_app","state":"exited"}`)
			unlock, err := h.lock(compose.WithDockerContext(t.Context(), "fixture"), lockDeploy)
			if err != nil {
				t.Fatalf("cannot retry after migration finishes: %v", err)
			}
			if err := unlock(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestMigrationConsent distinguishes reconciling a release from resuming an existing App.
func TestMigrationConsent(t *testing.T) {
	h := liveHostFixture(t)
	h.record.History.Active.Migrates = true
	h.record.History.Active.Binding += "migrations: [migrate_app]\n"
	d := h.managedCommand(nil, false, true)
	for _, tc := range []struct {
		action string
		warn   bool
	}{
		{"up", true}, {"up app", true}, {"start", false}, {"restart app", false},
		{"start migrate_app", true}, {"restart app migrate_app", true}, {"stop", false},
	} {
		d.args = strings.Fields(tc.action)
		_, _, err := captureUseOutput(t, func() error {
			_, err := h.runtime(t.Context(), d, io.Discard)
			return err
		})
		if err == nil || !strings.Contains(err.Error(), "Confirmation required") || strings.Contains(err.Error(), "rerun migrations") != tc.warn {
			t.Errorf("unexpected confirmation for %s: %v", tc.action, err)
		}
	}
	if warning := (composeDeployment{}).operationWarning("", []string{"up"}); strings.Contains(warning, "migrations") {
		t.Fatalf("warned for a release without migrations: %s", warning)
	}
	custom := composeDeployment{Binding: compose.Binding{Migrations: []string{"prepare"}}}
	if warning := custom.operationWarning("", []string{"restart"}); !strings.Contains(warning, "rerun migrations") {
		t.Fatalf("custom bindings keep their own dependencies: %s", warning)
	}
}

// TestMigrationServiceControls keeps generated dependencies for deploy and up
// while preventing routine starts from running a one-shot migration again.
func TestMigrationServiceControls(t *testing.T) {
	const manifest = compose.GeneratedHeader + `services:
  app: {depends_on: {migrate_app: {condition: service_completed_successfully}}}
  migrate_app: {image: shop-app, depends_on: {db: {condition: service_healthy}}}
  db: {image: postgres}
  jobs: {depends_on: {migrate_jobs: {condition: service_completed_successfully}}}
  migrate_jobs: {image: shop-jobs}
volumes: {app-data: {}}
`
	t.Chdir(t.TempDir())
	if err := os.WriteFile("compose.yaml", []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	d := composeDeployment{generated: true, Binding: compose.Binding{Project: "shop", Files: []string{"compose.yaml"}, Migrations: []string{"migrate_app", "migrate_jobs"}}}
	for _, op := range []string{"start", "restart", "up"} {
		for _, saved := range []string{"", manifest} {
			d.savedManifest = saved
			cmd, err := d.command(t.Context(), []string{op, "app"})
			if err != nil {
				t.Fatal(err)
			}
			if op == "up" && saved == "" {
				if cmd.Stdin != nil {
					t.Fatal("portable up stopped using the original file")
				}
				continue
			}
			raw, err := io.ReadAll(cmd.Stdin)
			if err != nil {
				t.Fatal(err)
			}
			if op == "up" {
				if string(raw) != manifest {
					t.Fatal("up lost migration dependencies")
				}
				continue
			}
			var doc struct {
				Services map[string]struct {
					Depends map[string]struct{ Condition string } `yaml:"depends_on"`
				}
				Volumes map[string]any
			}
			if err := yaml.Unmarshal(raw, &doc); err != nil {
				t.Fatal(err)
			}
			app := doc.Services["app"]
			if len(app.Depends) != 1 || app.Depends["db"].Condition != "service_healthy" || len(doc.Services["jobs"].Depends) != 0 ||
				len(doc.Services) != 5 || len(doc.Volumes) != 1 {
				t.Fatalf("%s did not isolate migrations: %s", op, raw)
			}
		}
	}
	for _, bad := range []string{"services: [", "services: {app: {}}", "services: {migrate_app: {}}"} {
		d.savedManifest = bad
		if _, err := d.command(t.Context(), []string{"start"}); err == nil {
			t.Fatal("accepted an incomplete generated dependency graph")
		}
	}
}

// TestStartServiceSelection uses Compose's enabled services so profiles and
// operator-defined services survive without implicitly running a migration.
func TestStartServiceSelection(t *testing.T) {
	fakeHost(t, `"compose config")
test "$3" = --services || exit 1
echo app migrate_app worker db;;`)
	d := composeDeployment{generated: true, Binding: compose.Binding{Migrations: []string{"migrate_app"}}}
	for _, op := range []string{"start", "restart"} {
		for _, suffix := range []string{"", " app", " migrate_app"} {
			want := op + suffix
			if suffix == "" {
				want += " app worker db"
			}
			cmd, err := d.lifecycle(t.Context(), []string{"compose"}, strings.Fields(op+suffix))
			if err != nil || strings.Join(cmd.Args[2:], " ") != want {
				t.Fatalf("expected %s, got %v, %v", want, cmd, err)
			}
		}
	}
	d.Migrations = []string{"migrate_app", "app", "worker", "db"}
	if cmd, err := d.lifecycle(t.Context(), []string{"compose"}, []string{"start"}); cmd != nil || err == nil || !strings.Contains(err.Error(), "no runtime services") {
		t.Fatalf("empty service selection would start migrations: %v, %v", cmd, err)
	}
}
