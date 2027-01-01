package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"goforj.dev/internal/deploy/hoststate"
)

// TestStatusRetainedArtifacts keeps blob recovery and image reuse consistent without changing the host.
func TestStatusRetainedArtifacts(t *testing.T) {
	for _, tc := range []struct {
		name, blobs, images, recipe string
		override, wantOK            bool
		wantInspects, wantChecks    int
	}{
		{"available blobs", "all", "none", "managed", false, true, 0, 1},
		{"retained images", "none", "all", "managed", false, true, 1, 1},
		{"unavailable helper", "unavailable", "all", "managed", false, true, 1, 1},
		{"partial with remaining blob", "worker", "app", "managed", false, true, 1, 2},
		{"partial without remaining blob", "none", "app", "managed", false, false, 1, 2},
		{"missing images", "none", "none", "managed", false, false, 1, 1},
		{"wrong labels", "none", "wrong", "managed", false, false, 1, 1},
		{"override", "none", "all", "managed", true, false, 0, 1},
		{"legacy recipe", "none", "all", "legacy", false, false, 0, 1},
		{"unknown label", "none", "all", "unknown", false, false, 0, 1},
		{"operator image", "none", "all", "custom", false, false, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := fakeHost(t, `"run --rm")
 case "$*" in
 *state.json*) printf 'present\n';/bin/cat host.state;exit 0;;
 esac
 echo check >>checks
 test "$BLOBS" != unavailable || exit 125
 while IFS= read -r digest; do
   test "$BLOBS" = all || { test "$BLOBS" = worker && test "$digest" = "$WORKER_BINARY"; } || exit 1
 done;;
"image inspect")
 echo inspect >>inspects
 case "$IMAGES" in
 all) printf '%s %s\n%s %s\n' "$APP_IMAGE" "$APP_LABEL" "$WORKER_IMAGE" "$WORKER_LABEL";;
 app) printf '%s %s\n' "$APP_IMAGE" "$APP_LABEL";exit 1;;
 wrong) printf '%s wrong\n%s wrong\n' "$APP_IMAGE" "$WORKER_IMAGE";;
 *) exit 1;;
 esac;;`)
			h.shared.Host = "ops@fixture"
			h.store.Args = []string{"--host", "ssh://ops@fixture"}
			r := h.record.History.Active
			r.Apps = []string{"app", "worker"}
			r.Manifest = deploymentHeader + "services:\n"
			for i, service := range r.Apps {
				binary := strings.Repeat(string(rune('c'+i)), 64)
				name := "image-" + binary
				a := artifact{Binary: binary, Dockerfile: imageRecipe("FROM scratch\n", binary)}
				if tc.recipe == "legacy" {
					a.Dockerfile = "FROM scratch\n"
				} else if tc.recipe == "unknown" {
					a.Dockerfile = "FROM scratch\nLABEL " + artifactLabel + "=unknown\n"
				}
				tag := releaseImageName(r.Project, service, "./"+name)
				if tc.recipe == "custom" {
					tag = "operator/" + service + ":latest"
				}
				r.Manifest += fmt.Sprintf("  %s: {build: ./%s, image: %s}\n", service, name, tag)
				h.record.Artifacts[name] = a
				prefix := strings.ToUpper(service)
				t.Setenv(prefix+"_BINARY", binary)
				t.Setenv(prefix+"_IMAGE", tag)
				t.Setenv(prefix+"_LABEL", a.imageLabel())
			}
			if tc.override {
				r.overrides = map[string]imageOverride{"app": {image: true}}
			}
			t.Setenv("BLOBS", tc.blobs)
			t.Setenv("IMAGES", tc.images)
			if err := h.checkArtifacts(t.Context(), r); (err == nil) != tc.wantOK {
				t.Fatalf("unexpected artifact availability: %v", err)
			}
			for path, want := range map[string]int{"checks": tc.wantChecks, "inspects": tc.wantInspects} {
				data, err := os.ReadFile(path)
				if err != nil && !os.IsNotExist(err) || strings.Count(string(data), "\n") != want {
					t.Fatalf("%s: expected %d calls, got %q, %v", path, want, data, err)
				}
			}
			if h.work != nil {
				t.Fatal("status materialized deployment inputs")
			}
			calls, err := os.ReadFile("docker.log")
			if err != nil || strings.Contains(string(calls), "dd iflag=fullblock") || strings.Contains(string(calls), "compose ") {
				t.Fatalf("status downloaded or changed deployment inputs: %s, %v", calls, err)
			}
			if strings.Contains(string(calls), "--host ssh://ops@fixture image inspect ") != (tc.wantInspects > 0) {
				t.Fatalf("image inspection left the selected Docker host: %s", calls)
			}
		})
	}
}

// TestStatusRetainedArtifactsPreservesFailures never masks a canceled request or unconfirmed cleanup.
func TestStatusRetainedArtifactsPreservesFailures(t *testing.T) {
	h := hostDeployment{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct {
		ctx context.Context
		err error
	}{
		{ctx, errors.New("blob check canceled")},
		{t.Context(), fmt.Errorf("blob check: %w", hoststate.ErrCleanupUnconfirmed)},
	} {
		if got := h.checkRetainedArtifacts(tc.ctx, deploymentRelease{}, tc.err); got != tc.err {
			t.Fatalf("lost original failure: %v", got)
		}
	}
}

// TestStatusRetainedImageRollback advertises the rollback that can reuse a previous image without its blob.
func TestStatusRetainedImageRollback(t *testing.T) {
	h := fakeHost(t, `"run --rm")
 case "$*" in
 *state.json*) printf 'present\n';/bin/cat host.state;exit 0;;
 *) exit 1;;
 esac;;
"image inspect") printf '%s %s\n' "$PREVIOUS_IMAGE" "$PREVIOUS_LABEL";;`)
	r := h.record.History.Active
	build := strings.Repeat("d", 64)
	name := "image-" + build
	a := artifact{Binary: build, Dockerfile: imageRecipe("FROM scratch\n", build)}
	tag := releaseImageName(r.Project, "app", "./"+name)
	r.Manifest = deploymentHeader + fmt.Sprintf("services: {app: {build: ./%s, image: %s, labels: {dev.goforj.build: %s}}}\n", name, tag, build)
	r.ID = buildSetID(map[string]string{"app": build})
	h.record.Artifacts[name] = a
	h.record.History.Previous = r
	writeFakeHost(t, h)
	t.Setenv("PREVIOUS_IMAGE", tag)
	t.Setenv("PREVIOUS_LABEL", a.imageLabel())
	before, err := os.ReadFile("host.state")
	if err != nil {
		t.Fatal(err)
	}
	out, _, err := captureUseOutput(t, func() error { return (&StatusCmd{JSON: true}).Run(t.Context()) })
	var status deploymentStatus
	if err != nil || json.Unmarshal([]byte(out), &status) != nil || !status.RollbackAvailable || status.RollbackReason != "" {
		t.Fatalf("retained image rollback unavailable: %s, %v", out, err)
	}
	after, err := os.ReadFile("host.state")
	if err != nil || string(after) != string(before) {
		t.Fatalf("status changed host state: %v", err)
	}
	for _, path := range []string{deploymentDir, "changes"} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("status changed deployment at %s: %v", path, err)
		}
	}
}
