// Package http exercises an owner-supplied dashboard in a generated HTTP App.
package http

import (
	"net/http/httptest"
	"testing"
)

// TestProjectDashboard exercises the Project's actual HTTP bootstrap with its own embedded dashboard.
func TestProjectDashboard(t *testing.T) {
	t.Setenv("LIGHTHOUSE_ENABLED", "true")
	t.Setenv("LIGHTHOUSE_ALLOW_REMOTE", "true")
	server := newMaintenanceTestServer(t)
	for path, want := range map[string]string{"/lighthouse/routes": `<script src="/lighthouse/assets/owner.js"></script>`, "/lighthouse/assets/owner.js": "window.owner = true"} {
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != 200 || rec.Body.String() != want {
			t.Fatalf("%s: status %d body %q", path, rec.Code, rec.Body.String())
		}
	}
}
