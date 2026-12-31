package deploy

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

// TestDeploymentShutdownBudgets links the two sequential runtime phases to
// the generated manifest and the saved release used by another operator.
func TestDeploymentShutdownBudgets(t *testing.T) {
	writePreviewFixture(t, "cli, web_api, database_sqlite")
	for _, tc := range []struct {
		name, settings, app, invoices string
		recovery                      time.Duration
	}{
		{"defaults", "", "65s", "65s", 3 * time.Minute},
		{"inherited", "APP_SHUTDOWN_TIMEOUT=90s", "185s", "185s", 5 * time.Minute},
		{"named", "APP_SHUTDOWN_TIMEOUT=15s\nINVOICES_APP_SHUTDOWN_TIMEOUT='1m15s'", "35s", "155s", 270 * time.Second},
		{"round up", "APP_SHUTDOWN_TIMEOUT=30.25s\nINVOICES_APP_SHUTDOWN_TIMEOUT=1ms", "66s", "6s", 181 * time.Second},
		{"runtime fallback", "APP_SHUTDOWN_TIMEOUT=bad\nINVOICES_APP_SHUTDOWN_TIMEOUT=0s", "65s", "65s", 3 * time.Minute},
		{"empty overlay", "APP_SHUTDOWN_TIMEOUT=45s\nINVOICES_APP_SHUTDOWN_TIMEOUT=", "95s", "65s", 210 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile("production.env", []byte("APP_NAME=Shop\n"+tc.settings+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			plan, err := planTargetInputs(".", "production", nil, "production.env")
			if err != nil {
				t.Fatal(err)
			}
			for name, want := range map[string]string{"app": tc.app, "migrate_app": tc.app, "invoices": tc.invoices} {
				if got := plan.Services[name]["stop_grace_period"]; got != want {
					t.Errorf("stop grace for %s = %v, want %s", name, got, want)
				}
			}
			data, err := yaml.Marshal(plan.deploymentStack)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := recoveryTimeout(data); err != nil || got != tc.recovery {
				t.Errorf("recovery timeout = %s, %v, want %s", got, err, tc.recovery)
			}
		})
	}
}

// TestSavedStopGrace checks that a fresh operator gets the actual Compose
// deadline without using their local environment or printing resolved secrets.
func TestSavedStopGrace(t *testing.T) {
	h := fakeHost(t, `"compose --project-name")
  test "$*" = "compose --project-name shop-production --env-file .env --file - --file compose.override.yaml config"
  test -z "${STOP_GRACE:-}" && test -z "${COMPOSE_PROFILES:-}" || exit 2
  /bin/cat >received
  /usr/bin/grep -q 'stop_grace_period: 65s' received || exit 3
  test -z "${DOCKER_HOST:-}" || exit 4
  /bin/cat result
  if test -f failed; then echo private-setting >&2; exit 5; fi;;`)
	t.Setenv("STOP_GRACE", "6s")
	t.Setenv("DOCKER_HOST", "tcp://unused:2375")
	t.Setenv("COMPOSE_PROFILES", "local")
	r := h.record.History.Active
	r.Manifest += "    stop_grace_period: 65s\n"
	r.work = &releaseWork{dir: os.Getenv("FORJ_FAKE_DIR")}
	args := []string{"--host", "ssh://ops@fixture"}
	check := func(want time.Duration) {
		t.Helper()
		start := time.Now()
		ctx, cancel, err := r.recoveryContext(t.Context(), args)
		if err != nil {
			t.Fatal(err)
		}
		defer cancel()
		deadline, ok := ctx.Deadline()
		if !ok || deadline.Before(start.Add(want)) || deadline.After(time.Now().Add(want)) {
			t.Errorf("recovery deadline = %v, want %v from now", deadline, want)
		}
	}
	check(3 * time.Minute)
	if err := r.work.settings([]byte("STOP_GRACE=365s\n"), []byte("services:\n  app:\n    ports: ['8080:80']\n")); err != nil {
		t.Fatal(err)
	}
	check(3 * time.Minute)
	if _, err := os.Stat("docker.log"); !os.IsNotExist(err) {
		t.Fatalf("ordinary recovery should not start Docker, stat docker.log: %v", err)
	}
	if err := r.work.settings(nil, []byte("services:\n  app:\n    stop_grace_period: ${STOP_GRACE}\n")); err != nil {
		t.Fatal(err)
	}
	save := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	save("result", "services:\n  app:\n    stop_grace_period: 6m5s\n    build:\n      context: ./test\n  worker:\n    stop_grace_period: 45s\n")
	check(8 * time.Minute)
	r.Manifest += "    environment: {FORJ_APP: app, DB_DRIVER: postgres}\n"
	if err := r.work.settings([]byte("STOP_GRACE=365s\nDB_HOST=db\n"), nil); err != nil {
		t.Fatal(err)
	}
	check(8 * time.Minute)
	if raw, err := os.ReadFile("received"); err != nil || !strings.Contains(string(raw), "DB_HOST:") {
		t.Errorf("saved connection settings were not pinned: %v", err)
	}
	for _, output := range []string{"", "services: [private-setting", "services: {app: {stop_grace_period: private-setting}}", "failed"} {
		if output == "failed" {
			save("failed", "")
		}
		save("result", output)
		_, _, err := r.recoveryContext(t.Context(), args)
		if err == nil || strings.Contains(err.Error(), "private-setting") {
			t.Fatalf("invalid config should fail privately: %v", err)
		}
	}
	r.work.dir = t.TempDir()
	if err := os.Mkdir(filepath.Join(r.work.dir, "compose.override.yaml"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.recoveryContext(t.Context(), args); err == nil {
		t.Fatal("accepted an unreadable override")
	}
}

// TestStopPolicyFailure verifies that neither recovery path starts a change
// when the saved settings cannot be resolved within a known stop budget.
func TestStopPolicyFailure(t *testing.T) {
	h := fakeHost(t, `"compose --project-name") echo private-setting >&2; exit 1;;`)
	r := h.record.History.Active
	r.work = &releaseWork{dir: t.TempDir()}
	if err := r.work.settings(h.record.Environment, []byte("services: {app: {stop_grace_period: 365s}}\n")); err != nil {
		t.Fatal(err)
	}
	var err error
	r.Inputs, err = r.work.inputs()
	if err != nil {
		t.Fatal(err)
	}
	history := deploymentHistory{Active: r, Previous: r}
	for _, err := range []error{
		r.restore(t.Context(), nil, nil, nil),
		history.rollback(t.Context(), "", nil, rollbackSwitch{}, nil),
	} {
		if err == nil || !strings.Contains(err.Error(), "resolve saved Compose stop grace") || strings.Contains(err.Error(), "private-setting") {
			t.Fatalf("unexpected recovery result: %v", err)
		}
	}
	r.Manifest += "    environment: {DB_DRIVER: postgres}\n"
	if err := os.Remove(filepath.Join(r.work.dir, ".env")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.recoveryContext(t.Context(), nil); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing saved input: %v", err)
	}
}

// TestTemporaryAppShutdown uses the retained candidate's own stop policy
// after an interruption, even if the current checkout changed its settings.
func TestTemporaryAppShutdown(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		want      time.Duration
	}{
		{"older candidate", "", 80 * time.Second},
		{"configured", "185", 200 * time.Second},
		{"zero", "0", 15 * time.Second},
		{"malformed", "bad", 0},
		{"negative", "-1", 0},
		{"inspect failed", "unavailable", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeHost(t, `"container inspect")
  test "$POLICY" != unavailable || exit 1
  printf '%s\n' "$POLICY";;
"stop "*) echo stopped >stopped;;`)
			t.Setenv("POLICY", tc.raw)
			id := strings.Repeat("e", 64)
			got, err := handoffStopTimeout(t.Context(), nil, id)
			if got != tc.want || (err != nil) != (tc.want == 0) {
				t.Fatalf("handoff stop timeout = %s, err = %v", got, err)
			}
			err = stopHandoff(t.Context(), nil, id)
			_, statErr := os.Stat("stopped")
			if (err != nil) != (tc.want == 0) || (statErr != nil) != (tc.want == 0) {
				t.Fatalf("stop result = %v, marker = %v", err, statErr)
			}
		})
	}
	fakeHost(t, `"container inspect") echo 185;;
"stop "*) echo disconnected >&2;exit 255;;`)
	if err := stopHandoff(t.Context(), nil, strings.Repeat("e", 64)); !errors.Is(err, errComposeExitUnconfirmed) || !strings.Contains(err.Error(), "disconnected") {
		t.Fatalf("lost uncertain stop: %v", err)
	}
}
