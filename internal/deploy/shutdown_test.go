package deploy

import (
	"errors"
	"os"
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
			r := deploymentRelease{Manifest: string(data)}
			if got := r.recoveryTimeout(); got != tc.recovery {
				t.Errorf("recovery timeout = %s, want %s", got, tc.recovery)
			}
		})
	}
	if got := (deploymentRelease{Manifest: "broken: ["}).recoveryTimeout(); got != 3*time.Minute {
		t.Fatalf("malformed manifest lost recovery limit: %s", got)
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
