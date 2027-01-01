package deploy

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// TestPendingDeployWithDrainingRoute preserves the withdrawal step that blocks
// another deploy after the active release has been restored.
func TestPendingDeployWithDrainingRoute(t *testing.T) {
	h := fakeHost(t, `"ps --no-trunc") echo 'shop-production-ingress' ;;
"exec forj-ingress") echo '[]' ;;`)
	active := &h.record.History.Active
	active.Domain = "shop.example.com"
	h.record.Withdrawn = true
	h.record.Pending = &pendingRelease{Release: *active, Environment: h.record.Environment}
	h.record.Pending.Release.ID = strings.Repeat("b", 64)
	writeFakeHost(t, h)
	for _, structured := range []bool{false, true} {
		out, _, err := captureUseOutput(t, func() error {
			return (&StatusCmd{Target: "production", JSON: structured}).Run(t.Context())
		})
		if err != nil {
			t.Fatal(err)
		}
		if structured {
			var status deploymentStatus
			if err := json.Unmarshal([]byte(out), &status); err != nil || status.Pending == nil || status.Pending.Operation != "deploy" {
				t.Fatalf("missing pending deployment: %s, %v", out, err)
			}
			out = status.Pending.Recovery
		}
		if !strings.Contains(out, "forj deploy:unroute --target production") || strings.Contains(out, "retrying forj deploy --target production") {
			t.Fatalf("lost route recovery: %s", out)
		}
	}
}

// TestDeploymentPendingStatus keeps unfinished operations distinct from committed releases.
func TestDeploymentPendingStatus(t *testing.T) {
	for _, operation := range []string{"first", "update", "rollback", "blocked rollback"} {
		t.Run(operation, func(t *testing.T) {
			h := fakeHost(t, "")
			active := h.record.History.Active
			pending := active
			pending.ID = strings.Repeat("d", 64)
			pending.Revision, pending.DeployedAt = "pending-revision", "2026-12-30T10:00:00Z"
			pending.Manifest += "\n# private-manifest-content\n"
			pending.Binding += "# private-binding-content\n"
			h.record.Pending = &pendingRelease{Release: pending, Environment: []byte("PRIVATE=pending-secret\n"), Override: []byte("services: {} # private-override-content\n")}
			rollback := strings.Contains(operation, "rollback")
			h.record.Pending.Rollback = rollback
			if operation == "first" {
				h.record.History = deploymentHistory{}
			} else if rollback {
				h.record.History.Previous = pending
				if operation == "blocked rollback" {
					h.record.History.Active.Migrates = true
					h.record.History.Active.Binding += "migrations: [migrate_app]\n"
				}
			}
			writeFakeHost(t, h)
			before, err := os.ReadFile("host.state")
			if err != nil {
				t.Fatal(err)
			}
			out, _, runErr := captureUseOutput(t, func() error { return (&StatusCmd{Target: "production", JSON: true}).Run(t.Context()) })
			if (runErr != nil) != (operation == "first") || runErr != nil && !strings.Contains(runErr.Error(), "unfinished first deployment") {
				t.Fatalf("unexpected exit: %v", runErr)
			}
			var status deploymentStatus
			if err := json.Unmarshal([]byte(out), &status); err != nil {
				t.Fatalf("invalid status JSON: %v: %s", err, out)
			}
			if status.Pending == nil || status.Pending.Release != pending.summary() || status.Pending.Operation != map[bool]string{false: "deploy", true: "rollback"}[rollback] {
				t.Fatalf("missing pending summary: %s", out)
			}
			for _, want := range []string{"forj use production ps -a", "forj use production logs --tail 30"} {
				if !strings.Contains(status.Pending.Recovery, want) {
					t.Fatalf("missing %q: %s", want, out)
				}
			}
			if rollback {
				if status.RollbackAvailable != (operation == "rollback") {
					t.Fatalf("unexpected rollback fixture eligibility: %s", out)
				}
				if strings.Contains(status.Pending.Recovery, "forj deploy:rollback --target production") != status.RollbackAvailable {
					t.Fatalf("rollback recovery contradicts availability: %s", out)
				}
			} else if !strings.Contains(status.Pending.Recovery, "forj deploy --target production") {
				t.Fatalf("missing deployment recovery: %s", out)
			}
			if operation == "first" {
				if status.Current.ID != "" || status.LiveRelease != "" || status.LiveState != "unfinished" || status.RollbackAvailable {
					t.Fatalf("pending release presented as committed: %s", out)
				}
			} else if status.Current != active.summary() {
				t.Fatalf("changed current release schema: %s", out)
			}
			text, _, textErr := captureUseOutput(t, func() error { return (&StatusCmd{Target: "production"}).Run(t.Context()) })
			if operation == "first" {
				if textErr == nil || !strings.Contains(textErr.Error(), status.Pending.Recovery) || !strings.Contains(textErr.Error(), "Pending dddddddddddd (deploy)") {
					t.Fatalf("lost first deployment diagnostics: %v", textErr)
				}
			} else if textErr != nil || !strings.Contains(text, "Pending  dddddddddddd") || !strings.Contains(text, status.Pending.Recovery) {
				t.Fatalf("text and JSON differ: %s, %v", text, textErr)
			}
			for _, private := range []string{"pending-secret", "private-manifest-content", "private-binding-content", "private-override-content", active.Inputs, "FROM scratch"} {
				if strings.Contains(out+text, private) {
					t.Fatalf("status exposed deployment input %q", private)
				}
			}
			after, err := os.ReadFile("host.state")
			if err != nil || string(before) != string(after) {
				t.Fatalf("inspection changed host state: %v", err)
			}
		})
	}
}

// TestDeploymentStatusWithoutPending preserves the successful JSON schema.
func TestDeploymentStatusWithoutPending(t *testing.T) {
	h := fakeHost(t, "")
	out, _, err := captureUseOutput(t, func() error { return (&StatusCmd{JSON: true}).Run(t.Context()) })
	var status deploymentStatus
	if err != nil || json.Unmarshal([]byte(out), &status) != nil || status.Current != h.record.History.Active.summary() || strings.Contains(out, `"pending"`) {
		t.Fatalf("changed successful status: %s, %v", out, err)
	}
}

// TestDeploymentPendingStatusFailures preserves host verification and reports JSON write failures.
func TestDeploymentPendingStatusFailures(t *testing.T) {
	h := fakeHost(t, "")
	h.record.Pending = &pendingRelease{Release: h.record.History.Active, Environment: h.record.Environment}
	h.record.History = deploymentHistory{}
	writeFakeHost(t, h)
	t.Setenv("FORJ_FAKE_DAEMON", "other")
	out, _, err := captureUseOutput(t, func() error { return (&StatusCmd{JSON: true}).Run(t.Context()) })
	if err == nil || !strings.Contains(err.Error(), "does not match this Docker daemon") || out != "" {
		t.Fatalf("reported unverified pending state: %s, %v", out, err)
	}
	t.Setenv("FORJ_FAKE_DAEMON", "prod")
	closed, err := os.CreateTemp(t.TempDir(), "closed-output")
	if err != nil {
		t.Fatal(err)
	}
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}
	original := os.Stdout
	os.Stdout = closed
	t.Cleanup(func() { os.Stdout = original })
	err = (&StatusCmd{JSON: true}).Run(t.Context())
	os.Stdout = original
	if err == nil || !strings.Contains(err.Error(), "file already closed") {
		t.Fatalf("lost structured output failure: %v", err)
	}
}
