package deploy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"goforj.dev/internal/compose"
)

// TestManagedActivation checks that controller promotion uses the host's
// exact inputs and transport, independent of the checkout or selected context.
func TestManagedActivation(t *testing.T) {
	for _, host := range []string{"", "ops@fixture"} {
		t.Run("host="+host, func(t *testing.T) {
			h := fakeHost(t, `"compose --project-name")
  test -z "${UNRELATED_APP_KEY-}"
  test -z "${COMPOSE_PROFILES-}"
  /bin/cat >activated
  if test -e disconnect; then exit 255; fi
  ;;`)
			t.Setenv("COMPOSE_PROFILES", "test")
			t.Setenv("UNRELATED_APP_KEY", "local")
			ctx := compose.WithDockerContext(t.Context(), "fixture")
			if err := h.workingFiles(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = h.work.close() })
			r := h.record.History.Active
			run := runOnHost(host, false)
			// Unrelated names in the checkout cannot redirect host activation.
			if err := os.WriteFile("forj.deploy.yml", []byte("invalid"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := run(ctx, r, "up"); err != nil {
				t.Fatal(err)
			}
			body, err := os.ReadFile("activated")
			if err != nil || string(body) != r.Manifest {
				t.Fatalf("wrong release manifest: %v, %q", err, body)
			}
			selector := "--context fixture"
			if host != "" {
				selector = "--host ssh://" + host
			}
			want := selector + " compose --project-name shop-production --env-file " + filepath.Join(h.work.dir, ".env") + " --project-directory " + h.work.dir + " --file - up --detach --wait"
			calls, err := os.ReadFile("docker.log")
			if err != nil || !strings.Contains(string(calls), want) || strings.Contains(string(calls), "volume create") {
				t.Fatalf("managed activation changed destination or acquired another lock: %v, %s", err, calls)
			}
			if err := os.WriteFile("disconnect", nil, 0600); err != nil {
				t.Fatal(err)
			}
			err = run(ctx, r, "up")
			if !errors.Is(err, errComposeExitUnconfirmed) {
				t.Fatalf("unconfirmed Compose exit lost: %v", err)
			}
			history := deploymentHistory{Active: r}
			got := history.recoverActivation(ctx, nil, nil, r, func(context.Context, deploymentRelease, string) error {
				t.Fatal("recovery raced an unconfirmed operation")
				return nil
			}, err)
			if got != err {
				t.Fatalf("unconfirmed result changed: %v", got)
			}
			r.Binding = "malformed: ["
			if err := run(ctx, r, "deploy"); err == nil || errors.Is(err, errComposeExitUnconfirmed) {
				t.Fatalf("unexpected invalid binding error: %v", err)
			}
		})
	}
}
