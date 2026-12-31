package deploy

import (
	"errors"
	"os"
	"strings"
	"testing"

	"goforj.dev/internal/deploy/hoststate"
)

// TestDeployReconcilesBeforeSource keeps a healthy saved release recoverable
// from a checkout that cannot build, while unfinished work follows the usual retry.
func TestDeployReconcilesBeforeSource(t *testing.T) {
	for _, scenario := range []string{"healthy", "first release", "withdrawal", "unfinished", "rollback", "held lock", "no pending"} {
		t.Run(scenario, func(t *testing.T) {
			h := fakeHost(t, `"compose version") echo 2.30;;
"ps -a")
 if test "$FORJ_TEST_UNFINISHED" != yes; then
  echo '{"project":"shop-production","service":"app","state":"running","status":"Up (healthy)","build":"AAAA"}'
 fi;;
"ps -aq") if test "$FORJ_TEST_WITHDRAWAL" = yes; then echo proxy; fi;;
"stop proxy"|"rm proxy"|"network ls") ;;`)
			t.Setenv("FORJ_TEST_UNFINISHED", "")
			t.Setenv("FORJ_TEST_WITHDRAWAL", "")
			if err := os.WriteFile("main.go", []byte("cannot compile this checkout\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if scenario != "no pending" {
				h.record.Pending = &pendingRelease{Release: h.record.History.Active, Environment: h.record.Environment, Rollback: scenario == "rollback"}
			}
			if scenario == "first release" {
				h.record.History = deploymentHistory{}
				h.record.Environment = nil
			}
			if scenario == "unfinished" {
				t.Setenv("FORJ_TEST_UNFINISHED", "yes")
			}
			if scenario == "withdrawal" {
				h.record.Pending.WithdrawPorts = true
				t.Setenv("FORJ_TEST_WITHDRAWAL", "yes")
			}
			if scenario == "held lock" {
				if err := os.WriteFile("owner", []byte("another operator"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			writeFakeHost(t, h)
			cmd := Cmd{Target: h.name, NoInteraction: true}
			want := "no HTTP, worker or scheduler role"
			switch scenario {
			case "healthy", "first release", "withdrawal":
				want = "recovered the prior release"
				cmd.EnvFile = "missing.env"
			case "rollback":
				want = "interrupted rollback"
			case "held lock":
				want = "deployment lock"
			}
			err := cmd.Run(t.Context())
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("expected %q before building, got %v", want, err)
			}
			calls, err := os.ReadFile("docker.log")
			if err != nil {
				t.Fatal(err)
			}
			if scenario == "no pending" && (strings.Contains(string(calls), "volume create") || strings.Contains(string(calls), "ps -a")) {
				t.Fatal("ordinary source preparation made recovery host calls")
			}
			if _, err := os.Stat("owner"); !os.IsNotExist(err) && scenario != "held lock" {
				t.Fatalf("source preparation or recovery retained the lock: %v", err)
			}
			saved, err := loadHost(t.Context(), h.destination, h.engine)
			if err != nil {
				t.Fatal(err)
			}
			recovered := scenario == "healthy" || scenario == "first release" || scenario == "withdrawal"
			if (saved.record.Pending == nil) != (recovered || scenario == "no pending") {
				t.Fatal("unexpected pending release in host history")
			}
			if recovered && saved.record.History.Active.ID != h.record.Pending.Release.ID {
				t.Fatal("recovery changed the saved release")
			}
			if scenario == "withdrawal" && (!saved.record.PortsWithdrawn || !strings.Contains(string(calls), "stop proxy")) {
				t.Fatal("recovery did not finish withdrawing the published ports")
			}
		})
	}
}

// TestReconcilePendingGuards keeps the early recovery path subject to the same
// host, snapshot, source revision, migration and port checks as final activation.
func TestReconcilePendingGuards(t *testing.T) {
	for _, scenario := range []string{"snapshot", "daemon", "revision", "migration", "ports", "cleanup"} {
		t.Run(scenario, func(t *testing.T) {
			h := fakeHost(t, `"ps -a")
 if test "$FORJ_TEST_GUARD" = migration; then
  echo '{"service":"migrate_app","state":"running"}'
 else
  echo '{"project":"shop-production","service":"app","state":"running","status":"Up (healthy)","build":"AAAA"}'
 fi;;
"ps -aq") if test "$FORJ_TEST_GUARD" = ports; then echo proxy; fi;;
"rm --force") if test "$FORJ_TEST_GUARD" = cleanup; then exit 1; fi;;
"ps --all") echo helper;;`)
			t.Setenv("FORJ_TEST_GUARD", scenario)
			h.record.Pending = &pendingRelease{Release: h.record.History.Active, Environment: h.record.Environment}
			if scenario == "migration" {
				h.record.Pending.Release.Migrates = true
				h.record.Pending.Release.Binding += "migrations: [migrate_app]\n"
			}
			writeFakeHost(t, h)
			cmd := Cmd{}
			want := ""
			switch scenario {
			case "snapshot":
				snapshot := h.snapshot
				h.record.Environment = []byte("APP_KEY=another-operator\n")
				writeFakeHost(t, h)
				h.snapshot = snapshot
				want = "another operator changed"
			case "daemon":
				t.Setenv("FORJ_FAKE_DAEMON", "different")
				want = "Docker daemon differs"
			case "revision":
				cmd.Revision = "invalid"
				want = "full lowercase Git commit"
			case "migration":
				want = "migration migrate_app"
			case "ports":
				want = "already publishes ports"
			case "cleanup":
				want = "kept the deployment lock"
			}
			err := cmd.reconcilePending(t.Context(), h)
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("expected %q, got %v", want, err)
			}
			_, lockErr := os.Stat("owner")
			if scenario == "cleanup" {
				if !errors.Is(err, hoststate.ErrCleanupUnconfirmed) || lockErr != nil {
					t.Fatalf("unconfirmed helper cleanup released the lock: %v, %v", err, lockErr)
				}
			} else if !os.IsNotExist(lockErr) || h.record.Pending == nil {
				t.Fatalf("failed guard changed the release or kept its lock: %v", lockErr)
			}
		})
	}
}

// TestReconcilePendingFinalCheck protects the build interval after an unfinished
// candidate releases its early lock, including activation by another operator.
func TestReconcilePendingFinalCheck(t *testing.T) {
	for _, changed := range []bool{false, true} {
		t.Run(map[bool]string{false: "became healthy", true: "changed snapshot"}[changed], func(t *testing.T) {
			h := fakeHost(t, `"ps -a")
 if test "$FORJ_TEST_READY" = yes; then
  echo '{"project":"shop-production","service":"app","state":"running","status":"Up (healthy)","build":"AAAA"}'
 fi;;`)
			t.Setenv("FORJ_TEST_READY", "")
			h.record.Pending = &pendingRelease{Release: h.record.History.Active, Environment: h.record.Environment}
			writeFakeHost(t, h)
			cmd := Cmd{}
			if err := cmd.reconcilePending(t.Context(), h); err != nil || h.record.Pending == nil {
				t.Fatalf("unfinished release did not continue through ordinary retry: %v", err)
			}
			if _, err := os.Stat("owner"); !os.IsNotExist(err) {
				t.Fatalf("build interval retained the host lock: %v", err)
			}
			t.Setenv("FORJ_TEST_READY", "yes")
			want := "recovered the prior release"
			if changed {
				snapshot := h.snapshot
				h.record.Environment = []byte("APP_KEY=another-operator\n")
				writeFakeHost(t, h)
				h.snapshot = snapshot
				want = "another operator changed"
			}
			stack := newDeploymentStack(h.project)
			err := cmd.apply(t.Context(), &deploymentPlan{deploymentStack: &stack}, h)
			if err == nil || !strings.Contains(err.Error(), want) || (h.record.Pending != nil) != changed {
				t.Fatalf("final verification did not honor the updated host: %v", err)
			}
			if _, err := os.Stat("owner"); !os.IsNotExist(err) {
				t.Fatalf("final verification retained the host lock: %v", err)
			}
		})
	}
}
