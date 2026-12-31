package deploy

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"goforj.dev/internal/compose"
	"goforj.dev/internal/deploy/targets"
)

// TestStagedDestination keeps a failed first release discoverable without
// allowing activation to proceed after a concurrent deploy.yaml edit.
func TestStagedDestination(t *testing.T) {
	for _, mode := range []string{"first", "locked", "CI"} {
		t.Run(mode, func(t *testing.T) {
			h := fakeHost(t, "")
			h.configured = false
			if err := os.Remove("deploy.yaml"); err != nil {
				t.Fatal(err)
			}
			if mode == "locked" {
				if err := os.MkdirAll("_data", 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join("_data", "forj"), nil, 0600); err != nil {
					t.Fatal(err)
				}
			} else if mode == "CI" {
				t.Setenv("CI", "true")
			}
			// A settings change after staging rejects activation before the child CLI starts.
			if err := h.prepareWork([]byte("APP_KEY=changed\n"), nil, nil); err != nil {
				t.Fatal(err)
			}
			defer h.work.close()
			h.record.Pending = &pendingRelease{Release: h.record.History.Active, Environment: h.record.Environment}
			h.record.History = deploymentHistory{}
			stack := newDeploymentStack(h.project)
			err := (Cmd{}).activateStaged(compose.WithDockerContext(t.Context(), "fixture"), &stack, h, h.record.History)
			if err == nil || h.record.Pending == nil || h.record.History.Active.Project != "" {
				t.Fatalf("expected the first release to stay pending: %v", err)
			}
			if mode == "locked" {
				if !strings.Contains(err.Error(), "release staged but the target was not recorded") {
					t.Fatalf("did not stop on write failure: %v", err)
				}
			} else if !strings.Contains(err.Error(), "production settings have changed") {
				t.Fatalf("lost activation failure: %v", err)
			}
			cfg, readErr := targets.Load()
			if readErr != nil || (cfg.Targets[h.name].Context == "fixture") != (mode == "first") {
				t.Fatalf("wrong saved destination: %+v, %v", cfg, readErr)
			}
			if strings.Contains(err.Error(), "forj use production ps -a") != (mode == "first") {
				t.Fatalf("inspection hint did not match the available destination: %v", err)
			}
		})
	}
}

// TestPendingDatabaseSettings protects generated passwords after a failed first
// migration without adopting an unrelated change to the production environment.
func TestPendingDatabaseSettings(t *testing.T) {
	first, added, external := managedPasswordKey("app"), managedPasswordKey("admin"), managedPasswordKey("web")
	active := "COLOR=green\n" + first + "=active\n"
	staged := "COLOR=red\n" + first + "=replaced\n" + added + "=generated\n" + external + "=unmanaged\n"
	for _, tc := range []struct {
		name, replacement, want string
		rollback, firstDeploy   bool
	}{
		{name: "fresh checkout", want: active + added + "=generated\n"},
		{name: "same input file", replacement: "COLOR=blue\n" + added + "=\n", want: "COLOR=blue\n" + added + "=generated\n"},
		{name: "explicit password", replacement: added + "=operator\n", want: added + "=operator\n"},
		{name: "rollback", rollback: true, want: active},
		{name: "first deployment", firstDeploy: true, want: staged},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := fakeHost(t, "")
			h.record.Environment = []byte(active)
			p := deploymentRelease{Migrates: true, Apps: []string{"app", "admin", "web"}, Manifest: compose.FileValue(first) + " " + compose.FileValue(added)}
			h.record.Pending = &pendingRelease{Release: p, Environment: []byte(staged), Rollback: tc.rollback}
			if tc.firstDeploy {
				h.record.History = deploymentHistory{}
				h.record.Environment = nil
			}
			var path string
			if tc.replacement != "" {
				path = "production.env"
				if err := os.WriteFile(path, []byte(tc.replacement), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := h.sourceInputs(path); err != nil {
				t.Fatal(err)
			}
			defer h.work.close()
			got, err := os.ReadFile(filepath.Join(h.work.dir, ".env"))
			if err != nil || string(got) != tc.want {
				t.Fatalf("retry settings differ from expected credentials: %v", err)
			}
			if path != "" {
				if original, err := os.ReadFile(path); err != nil || string(original) != tc.replacement {
					t.Fatal("retry rewrote the operator file")
				}
			}
		})
	}
}

// TestPendingInspection keeps a failed new migration visible to a fresh checkout
// without authorizing commands against an uncommitted first release.
func TestPendingInspection(t *testing.T) {
	for _, first := range []bool{true, false} {
		h := fakeHost(t, "")
		staged := h.record.History.Active
		staged.Manifest += "  migrate_app: {image: private-image}\n"
		h.record.Pending = &pendingRelease{Release: staged, Override: []byte("services: {extra: {image: private-image}}")}
		if first {
			h.record.History = deploymentHistory{}
		} else {
			h.record.Override = []byte("services: {existing: {image: private-image}}")
		}
		for _, args := range [][]string{{"logs", "--tail", "5", "migrate_app"}, {"ps", "-a"}} {
			cmd, err := h.runtime(t.Context(), h.managedCommand(args, true, false), io.Discard)
			if err != nil || cmd == nil {
				t.Fatalf("inspect %v: %v", args, err)
			}
			data, err := io.ReadAll(cmd.Stdin)
			if err != nil || !strings.Contains(string(data), "migrate_app:") || !strings.Contains(string(data), "extra:") ||
				strings.Contains(string(data), "existing:") == first || strings.Contains(string(data), "private-image") || h.work != nil {
				t.Fatalf("unexpected service inventory: %s, %v", data, err)
			}
		}
		if first {
			for _, op := range []string{"about", "up", "down", "migrate"} {
				if cmd, err := h.runtime(t.Context(), h.managedCommand([]string{op}, true, true), io.Discard); cmd != nil || err == nil || !strings.Contains(err.Error(), "no completed release") {
					t.Fatalf("first deployment allowed %s: %v", op, err)
				}
			}
		}
	}
}

// TestPendingMigrationRollback keeps status and consent consistent when a
// deployment introduced a database after two releases without migrations.
func TestPendingMigrationRollback(t *testing.T) {
	h := liveHostFixture(t)
	h.record.History.Previous = h.record.History.Active
	h.record.History.Previous.ID = strings.Repeat("b", 64)
	p := h.record.History.Active
	p.Migrates, p.ID = true, strings.Repeat("d", 64)
	p.Binding += "migrations: [migrate_app]\n"
	h.record.Pending = &pendingRelease{Release: p, Environment: h.record.Environment}
	writeFakeHost(t, h)
	for _, structured := range []bool{true, false} {
		out, _, err := captureUseOutput(t, func() error { return (&StatusCmd{JSON: structured}).Run(t.Context()) })
		if err != nil {
			t.Fatal(err)
		}
		if structured {
			var report deploymentStatus
			if err := json.Unmarshal([]byte(out), &report); err != nil || report.RollbackAvailable || !strings.Contains(report.RollbackReason, "unfinished") {
				t.Fatalf("incorrect rollback availability: %s, %v", out, err)
			}
		} else if !strings.Contains(out, "Pending  dddddddddddd") || !strings.Contains(out, "forj use production ps -a") {
			t.Fatalf("missing pending release and inspection hint: %s", out)
		}
	}
	if err := (&RollbackCmd{Target: "production", NoInteraction: true}).Run(t.Context()); err == nil || !strings.Contains(err.Error(), "deployment is unfinished") {
		t.Fatalf("rollback could overwrite pending credentials: %v", err)
	}
	if calls, err := os.ReadFile("docker.log"); err != nil || strings.Contains(string(calls), "volume create") {
		t.Fatalf("rollback reached the mutation path: %v", err)
	}
}

// TestMigrationRecoveryAdvice keeps inspection and recovery on the same target
// even when only one of the saved releases includes a migration service.
func TestMigrationRecoveryAdvice(t *testing.T) {
	for _, scenario := range []string{"first", "active", "previous"} {
		t.Run(scenario, func(t *testing.T) {
			h := liveHostFixture(t)
			history := &h.record.History
			if scenario != "first" {
				history.Previous = history.Active
				history.Previous.ID = strings.Repeat("b", 64)
			}
			migrating := &history.Active
			if scenario == "previous" {
				migrating = &history.Previous
			}
			migrating.Migrates = true
			migrating.Binding += "migrations: [migrate_app]\n"
			writeFakeHost(t, h)
			out, _, err := captureUseOutput(t, func() error { return (&StatusCmd{JSON: true}).Run(t.Context()) })
			var status deploymentStatus
			if err != nil || json.Unmarshal([]byte(out), &status) != nil || status.RollbackAvailable {
				t.Fatalf("unexpected recovery status %s, %v", out, err)
			}
			err = (&RollbackCmd{Target: "production", NoInteraction: true}).Run(t.Context())
			if err == nil || err.Error() != status.RollbackReason {
				t.Fatalf("status %q differs from rollback %v", status.RollbackReason, err)
			}
			for _, want := range []string{"forj deploy:rollback", "code-only", "current database schema", `forj deploy --target production --revision "$(git rev-parse HEAD)"`} {
				if !strings.Contains(status.RollbackReason, want) {
					t.Fatalf("missing %q in %q", want, status.RollbackReason)
				}
			}
			out, _, err = captureUseOutput(t, func() error { return (&StatusCmd{}).Run(t.Context()) })
			if err != nil || !strings.Contains(out, status.RollbackReason) {
				t.Fatalf("missing recovery instructions in %s, %v", out, err)
			}
		})
	}
}

// TestPendingMigrationRetry ensures a healthy unchanged App cannot certify a
// failed migration. A new live release still proves that activation completed.
func TestPendingMigrationRetry(t *testing.T) {
	h := fakeHost(t, "")
	active := &h.record.History.Active
	active.Migrates = true
	active.Binding += "migrations: [migrate_app]\n"
	h.record.Pending = &pendingRelease{Release: *active, Environment: h.record.Environment}
	if err := os.WriteFile("owner", []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := h.recoverPending(t.Context()); err != nil || h.record.Pending == nil {
		t.Fatalf("promoted the previous App as evidence of migration success: %v", err)
	}
	active.ID = strings.Repeat("d", 64)
	if err := h.recoverPending(t.Context()); err == nil || !strings.Contains(err.Error(), "recovered") || h.record.Pending != nil {
		t.Fatalf("did not recognize a distinct activated release: %v", err)
	}
}

// TestRecoverPendingRoute keeps an old upstream from certifying an interrupted port change.
func TestRecoverPendingRoute(t *testing.T) {
	for _, tc := range []struct {
		name, port, upstream, want string
	}{
		{"old port", "4000", "shop-production-web:3000", ""},
		{"temporary container", "4000", "shop-production-handoff:4000", ""},
		{"matching listener", "4000", "shop-production-web:4000", "recovered"},
		{"zero listener", "0", "shop-production-web:0", "valid App port"},
		{"bad listener", "65536", "shop-production-web:65536", "valid App port"},
		{"bad manifest", "malformed", "shop-production-web:3000", "read release listener"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := fakeHost(t, `"exec forj-ingress") echo '[{"project":"shop-production","domain":"shop.test","upstream":"`+tc.upstream+`"}]';;`)
			release := h.record.History.Active
			release.Domain = "shop.test"
			release.Manifest += "    environment: {API_HTTP_PORT: \"" + tc.port + "\"}\n"
			if tc.port == "malformed" {
				release.Manifest = "services: ["
			}
			h.record.Pending = &pendingRelease{Release: release, Environment: h.record.Environment}
			if err := os.WriteFile("owner", []byte("test"), 0600); err != nil {
				t.Fatal(err)
			}
			err := h.recoverPending(t.Context())
			if (tc.want == "" && err != nil) || (tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want))) {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
			if (h.record.Pending == nil) != (tc.want == "recovered") {
				t.Fatalf("wrong pending state for %q", tc.name)
			}
		})
	}
}

// TestRecoverPendingWithdrawal retries an interrupted port removal before advancing host history.
func TestRecoverPendingWithdrawal(t *testing.T) {
	for _, fail := range []bool{true, false} {
		t.Run(map[bool]string{true: "failed cleanup", false: "completed cleanup"}[fail], func(t *testing.T) {
			h := fakeHost(t, `"ps -aq") echo "owned";;
"stop owned") test ! -f fail;;
"rm owned"|"network ls") ;;`)
			h.record.Pending = &pendingRelease{Release: h.record.History.Active, Environment: h.record.Environment, WithdrawPorts: true}
			for _, path := range []string{"owner", "fail"} {
				if path == "fail" && !fail {
					continue
				}
				if err := os.WriteFile(path, []byte("test"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			err := h.recoverPending(t.Context())
			calls, readErr := os.ReadFile("docker.log")
			if readErr != nil || !strings.Contains(string(calls), "stop owned") {
				t.Fatalf("missing proxy cleanup: %s, %v", calls, readErr)
			}
			if fail {
				if err == nil || !strings.Contains(err.Error(), "--publish none") || h.record.Pending == nil || h.record.PortsWithdrawn || strings.Contains(string(calls), "start --attach") {
					t.Fatalf("advanced release after failed withdrawal: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "recovered") || h.record.Pending != nil || !h.record.PortsWithdrawn || !strings.Contains(string(calls), "rm owned") {
				t.Fatalf("did not complete withdrawal: %v", err)
			}
		})
	}
}
