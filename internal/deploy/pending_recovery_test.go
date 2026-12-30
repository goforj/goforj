package deploy

import (
	"os"
	"strings"
	"testing"
)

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
